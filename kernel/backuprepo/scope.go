// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package backuprepo

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ignore "github.com/sabhiram/go-gitignore"
	"github.com/siyuan-note/dejavu"
)

// BackupIgnoreLines 定义经独立审核的云端备份排除规则。
// 注意：刻意不读取工作空间内的 /.siyuan/syncignore，防止用户为局域网同步设置的排除项导致重要笔记漏备。
func BackupIgnoreLines() []string {
	return []string{
		// 根目录旧版同步配置（笔记本各自的 /<boxID>/.siyuan/conf.json 会被保留）
		"/.siyuan/conf.json",
		"/.siyuan/syncignore",
		// 设备本机状态、缓存与临时文件
		"/storage/local.json",
		"/storage/recent-doc.json",
		"/storage/ref-used.json",
		"/storage/view-state.json",
		"/storage/view-state-corrupted-*.json",
		// 首版不自动备份/恢复可执行插件、挂件、主题、图标与脚本片段
		"/plugins/**",
		"/widgets/**",
		"/themes/**",
		"/icons/**",
		"/storage/petal/**",
		"/storage/snippets/**",
	}
}

// BackupPathFilter 统一备份快照与范围盘点的路径过滤逻辑。
func BackupPathFilter(dataDir string, info os.FileInfo, absPath string) (bool, error) {
	rel, ok := dataRelativePath(dataDir, absPath)
	if !ok {
		return true, nil
	}
	// 显式允许遍历 .siyuan 目录以保留各笔记本配置（如 /<boxID>/.siyuan/conf.json），但不应用 syncignore。
	if ignored, err := dejavu.IgnorePath(info, absPath, rel, "", ".siyuan"); ignored || err != nil {
		return ignored, err
	}
	if info != nil && info.IsDir() {
		if rel == "/.siyuan/filesys_status_check" || rel == "/filesys_status_check" {
			return true, filepath.SkipDir
		}
		for _, excludedDir := range []string{"/plugins", "/widgets", "/themes", "/icons", "/storage/petal", "/storage/snippets"} {
			if rel == excludedDir {
				return true, filepath.SkipDir
			}
		}
		return true, nil
	}
	for _, name := range []string{"local.json", "recent-doc.json", "ref-used.json", "view-state.json"} {
		if rel == "/storage/"+name || strings.HasSuffix(rel, "data/storage/"+name) {
			return true, nil
		}
	}
	return false, nil
}

func dataRelativePath(dataDir, absPath string) (string, bool) {
	cleanData := filepath.Clean(dataDir)
	cleanAbs := filepath.Clean(absPath)
	if cleanData == cleanAbs {
		return "/", true
	}
	rel, err := filepath.Rel(cleanData, cleanAbs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return "/" + filepath.ToSlash(rel), true
}

// ScopeEntry 描述工作空间 data/ 中单个文件的备份覆盖分类。
type ScopeEntry struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Included bool   `json:"included"`
	Category string `json:"category"`
	Reason   string `json:"reason,omitempty"`
}

// ScopeReport 汇总备份范围清点结果，用于透明核查是否有遗漏或误纳入文件。
type ScopeReport struct {
	DataDir       string            `json:"dataDir"`
	IncludedCount int               `json:"includedCount"`
	IncludedBytes int64             `json:"includedBytes"`
	ExcludedCount int               `json:"excludedCount"`
	ExcludedBytes int64             `json:"excludedBytes"`
	ByCategory    map[string]int    `json:"byCategory"`
	Entries       []ScopeEntry      `json:"entries"`
}

// BuildScopeReport 逐项清点 dataDir 下的所有文件并输出覆盖报告。
func BuildScopeReport(dataDir string) (*ScopeReport, error) {
	cleanData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	matcher := ignore.CompileIgnoreLines(BackupIgnoreLines()...)
	report := &ScopeReport{
		DataDir:    cleanData,
		ByCategory: map[string]int{},
	}
	excludedDirPrefixes := []string{}
	err = filepath.WalkDir(cleanData, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == cleanData {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, ok := dataRelativePath(cleanData, p)
		if !ok {
			return nil
		}
		if d.IsDir() {
			if _, filterErr := BackupPathFilter(cleanData, info, p); filterErr == filepath.SkipDir {
				excludedDirPrefixes = append(excludedDirPrefixes, rel+"/")
			}
			return nil
		}

		included := true
		reason := ""
		for _, prefix := range excludedDirPrefixes {
			if strings.HasPrefix(rel, prefix) {
				included = false
				reason = classifyExcludeReason(rel)
				break
			}
		}
		if included {
			if ignored, filterErr := BackupPathFilter(cleanData, info, p); filterErr != nil && filterErr != filepath.SkipDir {
				return filterErr
			} else if ignored {
				included = false
				reason = classifyExcludeReason(rel)
			} else if matcher.MatchesPath(rel) {
				included = false
				reason = classifyExcludeReason(rel)
			}
		}

		cat := classifyPathCategory(rel)
		entry := ScopeEntry{
			Path:     rel,
			Size:     info.Size(),
			Included: included,
			Category: cat,
			Reason:   reason,
		}
		report.Entries = append(report.Entries, entry)
		if included {
			report.IncludedCount++
			report.IncludedBytes += info.Size()
			report.ByCategory[cat]++
		} else {
			report.ExcludedCount++
			report.ExcludedBytes += info.Size()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(report.Entries, func(i, j int) bool { return report.Entries[i].Path < report.Entries[j].Path })
	return report, nil
}

func classifyPathCategory(rel string) string {
	switch {
	case strings.HasPrefix(rel, "/assets/"):
		return "assets"
	case strings.HasPrefix(rel, "/storage/av/"):
		return "attribute_view"
	case strings.HasPrefix(rel, "/storage/riff/"):
		return "flashcards"
	case strings.HasPrefix(rel, "/templates/"):
		return "templates"
	case strings.HasPrefix(rel, "/emojis/"):
		return "emojis"
	case strings.HasSuffix(rel, "/.siyuan/conf.json") && rel != "/.siyuan/conf.json":
		return "notebook_config"
	case strings.HasSuffix(rel, ".sy"):
		return "documents"
	case strings.HasPrefix(rel, "/storage/"):
		return "storage_other"
	case strings.HasPrefix(rel, "/plugins/"), strings.HasPrefix(rel, "/widgets/"),
		strings.HasPrefix(rel, "/themes/"), strings.HasPrefix(rel, "/icons/"):
		return "extensions_and_appearance"
	default:
		return "other"
	}
}

func classifyExcludeReason(rel string) string {
	switch {
	case rel == "/.siyuan/conf.json", rel == "/.siyuan/syncignore":
		return "workspace_sync_meta"
	case strings.HasPrefix(rel, "/.siyuan/filesys_status_check/"), strings.HasPrefix(rel, "/filesys_status_check/"):
		return "fs_check_temp"
	case strings.HasPrefix(rel, "/plugins/"), strings.HasPrefix(rel, "/widgets/"),
		strings.HasPrefix(rel, "/themes/"), strings.HasPrefix(rel, "/icons/"),
		strings.HasPrefix(rel, "/storage/petal/"), strings.HasPrefix(rel, "/storage/snippets/"):
		return "excluded_extension_or_appearance"
	case strings.HasPrefix(rel, "/storage/local.json"), strings.HasPrefix(rel, "/storage/recent-doc.json"),
		strings.HasPrefix(rel, "/storage/ref-used.json"), strings.HasPrefix(rel, "/storage/view-state"):
		return "device_volatile_state"
	default:
		return "hidden_or_temp_file"
	}
}
