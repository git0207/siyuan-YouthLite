// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/88250/lute/ast"
	"github.com/siyuan-note/siyuan/kernel/av"
	"github.com/siyuan-note/siyuan/kernel/cache"
	"github.com/siyuan-note/siyuan/kernel/filesys"
	"github.com/siyuan-note/siyuan/kernel/util"
)

const docTreeDatabaseCacheMaxEntries = 4096

type docTreeDatabaseCacheEntry struct {
	dataDir    string
	modTime    int64
	size       int64
	avMutation uint64
	isDatabase bool
	avID       string
	boundRows  map[string]bool
	rowsDigest string
}

var docTreeDatabaseMu sync.RWMutex
var docTreeDatabaseCache = map[string]docTreeDatabaseCacheEntry{}
var docTreeAVRowDigests = map[string]string{}

func isIgnoredDatabaseText(text string) bool {
	return strings.TrimSpace(strings.ReplaceAll(text, "\u200b", "")) == ""
}

func isExportedCSVLinkHref(href string) bool {
	return strings.HasPrefix(href, "assets/") && strings.HasSuffix(strings.ToLower(href), ".csv")
}

// 只识别独立多维表页面：恰好包含一个有效原生多维表，允许空段落与导出的 CSV 附件链接。
func docTreeDatabaseID(root *ast.Node) string {
	if root == nil {
		return ""
	}
	id := ""
	for n := root.FirstChild; n != nil; n = n.Next {
		switch n.Type {
		case ast.NodeAttributeView:
			if id != "" || !ast.IsNodeIDPattern(n.AttributeViewID) {
				return ""
			}
			id = n.AttributeViewID
		case ast.NodeParagraph:
			for c := n.FirstChild; c != nil; c = c.Next {
				if c.Type == ast.NodeKramdownSpanIAL {
					continue
				}
				if c.Type == ast.NodeText && isIgnoredDatabaseText(string(c.Tokens)) {
					continue
				}
				if c.Type == ast.NodeTextMark && c.TextMarkType == "a" && isExportedCSVLinkHref(c.TextMarkAHref) {
					continue
				}
				return ""
			}
		case ast.NodeKramdownBlockIAL:
		default:
			return ""
		}
	}
	return id
}

type docTreeRawNode struct {
	Type            string            `json:"Type"`
	AttributeViewID string            `json:"AttributeViewID"`
	Data            string            `json:"Data"`
	TextMarkType    string            `json:"TextMarkType"`
	TextMarkAHref   string            `json:"TextMarkAHref"`
	Children        []*docTreeRawNode `json:"Children"`
}

func docTreeDatabaseIDFromJSON(raw []byte) string {
	if !bytes.Contains(raw, []byte(`"NodeAttributeView"`)) {
		return ""
	}
	var root docTreeRawNode
	if err := json.Unmarshal(raw, &root); err != nil || root.Type != "NodeDocument" {
		return ""
	}
	id := ""
	for _, n := range root.Children {
		if n == nil {
			continue
		}
		switch n.Type {
		case "NodeAttributeView":
			if id != "" || !ast.IsNodeIDPattern(n.AttributeViewID) {
				return ""
			}
			id = n.AttributeViewID
		case "NodeParagraph":
			for _, c := range n.Children {
				if c == nil || c.Type == "NodeKramdownSpanIAL" {
					continue
				}
				if c.Type == "NodeText" && isIgnoredDatabaseText(c.Data) {
					continue
				}
				if c.Type == "NodeTextMark" && c.TextMarkType == "a" && isExportedCSVLinkHref(c.TextMarkAHref) {
					continue
				}
				return ""
			}
		case "NodeKramdownBlockIAL":
		default:
			return ""
		}
	}
	return id
}

func docTreeBoundRows(values []*av.Value) map[string]bool {
	rows := map[string]bool{}
	for _, v := range values {
		if v != nil && !v.IsDetached && v.Block != nil && ast.IsNodeIDPattern(v.Block.ID) {
			rows[v.Block.ID] = true
		}
	}
	return rows
}

func docTreeBoundRowsFromAV(view *av.AttributeView) map[string]bool {
	if view == nil || len(view.Views) == 0 {
		return nil
	}
	for _, kv := range view.KeyValues {
		if kv != nil && kv.Key != nil && kv.Key.Type == av.KeyTypeBlock {
			return docTreeBoundRows(kv.Values)
		}
	}
	return map[string]bool{}
}

func docTreeRowsDigest(rows map[string]bool) string {
	if len(rows) == 0 {
		return ""
	}
	ids := make([]string, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	h := sha256.New()
	for _, id := range ids {
		h.Write([]byte(id))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func docTreeAVScopeBox(box string) string {
	if box != "" && IsEncryptedBox(box) {
		return box
	}
	return ""
}

func docTreeDatabaseCacheKey(box, p string) string {
	return box + "\x00" + p
}

func docTreeAVDigestKey(avBoxID, avID string) string {
	return util.DataDir + "\x00" + avBoxID + "\x00" + avID
}

func invalidateDocTreeDatabaseCache(box, p string) {
	docTreeDatabaseMu.Lock()
	defer docTreeDatabaseMu.Unlock()
	if box == "" {
		clear(docTreeDatabaseCache)
		return
	}
	if p != "" {
		delete(docTreeDatabaseCache, docTreeDatabaseCacheKey(box, p))
		return
	}
	prefix := box + "\x00"
	for k := range docTreeDatabaseCache {
		if strings.HasPrefix(k, prefix) {
			delete(docTreeDatabaseCache, k)
		}
	}
}

func docTreeDirHasChildDocs(box, p string) bool {
	directory := strings.TrimSuffix(p, ".sy")
	entries, err := os.ReadDir(filepath.Join(util.DataDir, box, directory))
	if err != nil || len(entries) == 0 {
		return false
	}
	for _, entry := range entries {
		if docTreeEntry(entry, box) {
			return true
		}
	}
	return false
}

// docTreeDatabaseState 返回文档是否为独立多维表页面及其绑定记录文档 ID 集合。
// 数据库读取失败或绑定关系无法确认时优先保留文档可见性（返回 false, nil, ""）。
func docTreeDatabaseState(box, p string) (bool, map[string]bool, string) {
	fullPath := filepath.Join(util.DataDir, box, p)
	info, err := os.Stat(fullPath)
	if err != nil {
		return false, nil, ""
	}
	modTime := info.ModTime().UnixNano()
	size := info.Size()
	avMutation := cache.GetAVDataMutationVersion()
	key := docTreeDatabaseCacheKey(box, p)

	docTreeDatabaseMu.RLock()
	entry, ok := docTreeDatabaseCache[key]
	docTreeDatabaseMu.RUnlock()
	if ok && entry.dataDir == util.DataDir && entry.modTime == modTime && entry.size == size && entry.avMutation == avMutation {
		return entry.isDatabase, entry.boundRows, entry.rowsDigest
	}

	tree, _, err := filesys.ReadTreeSnapshot(box, p)
	if err != nil {
		return false, nil, ""
	}
	id := docTreeDatabaseID(tree.Root)
	if id == "" {
		putDocTreeDatabaseCache(key, docTreeDatabaseCacheEntry{
			dataDir:    util.DataDir,
			modTime:    modTime,
			size:       size,
			avMutation: avMutation,
			isDatabase: false,
		})
		return false, nil, ""
	}
	avBoxID := docTreeAVScopeBox(box)
	view, err := av.ParseAttributeViewForIndexInBox(id, avBoxID)
	if err != nil || view == nil || view.ID != id || len(view.Views) == 0 {
		// 加载失败时不隐藏任何子文档，避免数据在界面上消失。
		return false, nil, ""
	}
	rows := docTreeBoundRowsFromAV(view)
	digest := docTreeRowsDigest(rows)
	putDocTreeDatabaseCache(key, docTreeDatabaseCacheEntry{
		dataDir:    util.DataDir,
		modTime:    modTime,
		size:       size,
		avMutation: avMutation,
		isDatabase: true,
		avID:       id,
		boundRows:  rows,
		rowsDigest: digest,
	})
	docTreeDatabaseMu.Lock()
	docTreeAVRowDigests[docTreeAVDigestKey(avBoxID, id)] = digest
	docTreeDatabaseMu.Unlock()
	return true, rows, digest
}

func putDocTreeDatabaseCache(key string, entry docTreeDatabaseCacheEntry) {
	docTreeDatabaseMu.Lock()
	defer docTreeDatabaseMu.Unlock()
	if len(docTreeDatabaseCache) >= docTreeDatabaseCacheMaxEntries {
		clear(docTreeDatabaseCache)
	}
	docTreeDatabaseCache[key] = entry
}

func onDocTreeDocumentWrite(box, documentPath string, before, after []byte) bool {
	invalidateDocTreeDatabaseCache(box, documentPath)
	return docTreeDatabaseIDFromJSON(before) != docTreeDatabaseIDFromJSON(after)
}

// onDocTreeAttributeViewSaved 在数据库绑定记录集合变化时主动失效文档树缓存并触发前端刷新。
func onDocTreeAttributeViewSaved(avID, avBoxID string) {
	if !ast.IsNodeIDPattern(avID) {
		return
	}
	digestKey := docTreeAVDigestKey(avBoxID, avID)
	docTreeDatabaseMu.RLock()
	prev, tracked := docTreeAVRowDigests[digestKey]
	docTreeDatabaseMu.RUnlock()
	if !tracked {
		return
	}
	view, err := av.ParseAttributeViewForIndexInBox(avID, avBoxID)
	var next string
	if err == nil && view != nil && view.ID == avID {
		next = docTreeRowsDigest(docTreeBoundRowsFromAV(view))
	} else {
		next = "invalid"
	}
	if prev == next {
		return
	}
	docTreeDatabaseMu.Lock()
	docTreeAVRowDigests[digestKey] = next
	docTreeDatabaseMu.Unlock()
	invalidateDocTreeDatabaseCache(avBoxID, "")
	cache.InvalidateDocTree(avBoxID)
	ReloadFiletree()
}
