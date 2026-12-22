// SPDX-License-Identifier: AGPL-3.0-or-later

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
	"github.com/siyuan-note/siyuan/kernel/lanrepo"
	"github.com/siyuan-note/siyuan/kernel/model"
	"github.com/siyuan-note/siyuan/kernel/util"
	"github.com/spf13/cobra"
)

func outsideWorkspace(path string) error {
	// 检查现有父目录，避免在工作空间内生成凭据或将凭据作为附件上传。
	dir := filepath.Clean(path)
	for {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			dir = real
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
			return err
		}
		dir = filepath.Dir(dir)
	}
	for {
		if util.IsWorkspaceDir(dir) {
			return errors.New("keep LAN store and pairing file outside all workspaces")
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
		dir = filepath.Dir(dir)
	}
}

func init() {
	lan := &cobra.Command{Use: "lan", Short: "Local network repository for Windows", SilenceUsage: true}
	var store, listen, pair string
	var decisions []string
	host := &cobra.Command{Use: "serve", Short: "Serve a dedicated HTTPS repository", Args: cobra.NoArgs,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			if dryRun || workspacePath != "" || !filepath.IsAbs(store) {
				return errors.New("specify a dedicated absolute --store path, without --workspace or --dry-run")
			}
			return outsideWorkspace(store)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return lanrepo.Serve(store, listen, func(addr string) {
				cmd.Printf("LAN HTTPS %s\nPairing file (private): %s\n", addr, filepath.Join(store, "pair.json"))
			})
		},
	}
	host.Flags().StringVar(&store, "store", "", "dedicated empty directory outside the workspace")
	host.Flags().StringVar(&listen, "listen", "127.0.0.1:19420", "private IP:port")
	syncCmd := &cobra.Command{Use: "sync", Short: "Synchronize a closed workspace once", Args: func(cmd *cobra.Command, args []string) error {
		if dryRun || !filepath.IsAbs(workspacePath) || !filepath.IsAbs(pair) {
			return errors.New("specify absolute --workspace and --pair paths without --dry-run")
		}
		if err := outsideWorkspace(pair); err != nil {
			return err
		}
		return cobra.NoArgs(cmd, args)
	}, PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		PersistentPostRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			// 普通 CLI 不获取桌面内核的工作空间锁，同步必须在打开数据库前独占该目录。
			lock := flock.New(filepath.Join(workspacePath, ".lock"))
			if ok, err := lock.TryLock(); err != nil || !ok {
				return errors.New("workspace busy or unavailable; close SiYuan first")
			}
			util.WorkspaceLock = lock
			defer util.UnlockWorkspace()
			if err := rootCmd.PersistentPreRunE(cmd, args); err != nil {
				return err
			}
			defer rootCmd.PersistentPostRunE(cmd, args)
			id, err := firstEncryptedNotebookID()
			if err != nil {
				return err
			}
			if id != "" {
				return fmt.Errorf("encrypted notebook %s is not supported", id)
			}
			result, err := model.SyncLANWorkspace(pair, decisions)
			if err != nil {
				return err
			}
			if err = json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
				return err
			}
			if len(result.Blocked) > 0 {
				return fmt.Errorf("database conflict: sync paused, %d ledger(s) need a decision; compare base.json, local.json and remote.json, then pass --resolve local:<ticket> or --resolve remote:<ticket> for each", len(result.Blocked))
			}
			if len(result.Conflicts) > 0 {
				cmd.PrintErrln("Conflict: check the workspace history before continuing.")
			}
			return nil
		}}
	syncCmd.Flags().StringVar(&pair, "pair", "", "private pairing file from LAN server")
	syncCmd.Flags().StringArrayVar(&decisions, "resolve", nil, "choose local:<ticket> or remote:<ticket> for each conflicted ledger (repeatable)")
	lan.AddCommand(host, syncCmd)
	rootCmd.AddCommand(lan)
}
