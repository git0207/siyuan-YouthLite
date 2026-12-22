// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/88250/gulu"
	"github.com/siyuan-note/dejavu"
	"github.com/siyuan-note/dejavu/entity"
)

type LedgerConflict struct {
	Path, Backup, Ticket string
	Rows                 []string
}

type LedgerPlan struct {
	Merged  []string
	Blocked []*LedgerConflict
}

func ledgerFiles(repo *dejavu.Repo, index *entity.Index) (map[string]*entity.File, error) {
	files := map[string]*entity.File{}
	err := repo.GetFilesIter(index, func(f *entity.File) error {
		if strings.HasPrefix(f.Path, "/storage/av/") && strings.HasSuffix(f.Path, ".json") {
			name := strings.TrimPrefix(f.Path, "/storage/av/")
			if !filepath.IsLocal(name) || filepath.Base(name) != name {
				return errLayout
			}
			files[f.Path] = f
		}
		return nil
	})
	return files, err
}

func sameVersion(a, b *entity.File) bool {
	return a == b || a != nil && b != nil && a.Size == b.Size && slices.Equal(a.Chunks, b.Chunks)
}

// parseLedgerDecisions 接受可重复的 local:<ticket> 或 remote:<ticket> 选项。
func parseLedgerDecisions(decisions []string) (map[string]string, error) {
	byTicket := map[string]string{}
	for _, decision := range decisions {
		side, ticket, ok := strings.Cut(decision, ":")
		if !ok || side != "local" && side != "remote" || len(ticket) != sha256.Size*2 {
			return nil, fmt.Errorf("invalid LAN decision %q: use local:<ticket> or remote:<ticket>", decision)
		}
		if _, err := hex.DecodeString(ticket); err != nil {
			return nil, fmt.Errorf("invalid LAN decision %q: ticket must be a hex digest", decision)
		}
		if _, ok := byTicket[ticket]; ok {
			return nil, fmt.Errorf("duplicate LAN decision for ticket %s", ticket)
		}
		byTicket[ticket] = side
	}
	return byTicket, nil
}

// PrepareLedgers 在工作空间锁和服务端独占会话内运行。发现冲突时，先保存三份输入，禁止发布未裁决的版本。
func PrepareLedgers(repo *dejavu.Repo, current *entity.Index, dataDir, root string, decisions []string) (plan LedgerPlan, err error) {
	decision, err := parseLedgerDecisions(decisions)
	if err != nil {
		return plan, err
	}
	base := &entity.Index{}
	ref, err := os.ReadFile(filepath.Join(repo.Path, "refs", "latest-sync"))
	if err == nil {
		base, err = repo.GetIndex(strings.TrimSpace(string(ref)))
		if err != nil {
			return plan, err
		}
	} else if !os.IsNotExist(err) {
		return plan, err
	}
	left, err := ledgerFiles(repo, current)
	if err != nil {
		return plan, err
	}
	old, err := ledgerFiles(repo, base)
	if err != nil {
		return plan, err
	}
	var changed []string
	for path, f := range left {
		if !sameVersion(f, old[path]) {
			changed = append(changed, path)
		}
	}
	for path := range old {
		if left[path] == nil {
			changed = append(changed, path)
		}
	}
	if len(changed) == 0 {
		if len(decision) > 0 {
			return plan, errors.New("stale LAN decision; retry without --resolve")
		}
		return plan, nil
	}
	slices.Sort(changed)
	head, err := repo.GetCloudLatest(nil)
	if err != nil {
		return plan, err
	}
	if head.ID == base.ID && len(decision) == 0 {
		return plan, nil
	}
	if head.ID == "" {
		return plan, errors.New("missing LAN sync target")
	}
	if _, err = repo.GetSyncCloudFiles(head, nil); err != nil {
		return plan, err
	}
	right, err := ledgerFiles(repo, head)
	if err != nil {
		return plan, err
	}
	type update struct {
		name             string
		original, merged []byte
	}
	var writes []update
	for _, path := range changed {
		b, l, r := old[path], left[path], right[path]
		if sameVersion(r, b) || sameVersion(l, r) {
			continue
		}
		if b == nil || l == nil || r == nil {
			return plan, fmt.Errorf("%s: missing common version or concurrent database removal; sync stopped", path)
		}
		if r.Updated > time.Now().UnixMilli()+time.Minute.Milliseconds() {
			return plan, errors.New("LAN clock skew: check both clocks before merging")
		}
		if err = repo.EnsureFileChunks(r, nil); err != nil {
			return plan, err
		}
		raw := make([][]byte, 3)
		for i, f := range []*entity.File{b, l, r} {
			raw[i], err = repo.OpenFile(f)
			if err != nil {
				return plan, err
			}
		}
		ticket := fmt.Sprintf("%x", sha256.Sum256([]byte(path+b.ID+l.ID+r.ID)))
		dir := filepath.Join(root, "recovery", ticket)
		if err = os.MkdirAll(dir, 0700); err != nil {
			return plan, err
		}
		for i, name := range []string{"base.json", "local.json", "remote.json"} {
			if err = gulu.File.WriteFileSafer(filepath.Join(dir, name), raw[i], 0600); err != nil {
				return plan, err
			}
		}
		prefer := decision[ticket]
		delete(decision, ticket)
		out, conflicts, e := mergeLedger(raw[0], raw[1], raw[2], prefer)
		if e != nil {
			return plan, fmt.Errorf("%s: %w; backups: %s", path, e, dir)
		}
		if out == nil {
			plan.Blocked = append(plan.Blocked, &LedgerConflict{Path: path, Backup: dir, Ticket: ticket, Rows: conflicts})
			continue
		}
		writes = append(writes, update{path, raw[1], out})
	}
	if len(plan.Blocked) > 0 {
		return plan, nil
	}
	if len(decision) > 0 {
		return plan, errors.New("stale LAN decision; retry without --resolve")
	}
	for _, w := range writes {
		dest := filepath.Join(dataDir, filepath.FromSlash(strings.TrimPrefix(w.name, "/")))
		before, e := os.ReadFile(dest)
		if e != nil || !bytes.Equal(before, w.original) {
			return plan, fmt.Errorf("database changed during sync: %s", w.name)
		}
		if err = gulu.File.WriteFileSafer(dest, w.merged, 0644); err != nil {
			return plan, err
		}
		dejavu.MarkFileChanged(dest)
		plan.Merged = append(plan.Merged, w.name)
	}
	return plan, nil
}
