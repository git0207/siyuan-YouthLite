// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package filesys

import (
	"bytes"
	"encoding/json"

	"github.com/siyuan-note/siyuan/kernel/cache"
	"github.com/siyuan-note/siyuan/kernel/treenode"
)

// OnDocumentTreeDatabaseWrite 由 model 层注入，在包含属性视图的文档写入时失效缓存并判断是否发生多维表页面状态变化。
var OnDocumentTreeDatabaseWrite func(box, documentPath string, before, after []byte) bool

// OnDocumentTreeStructureReload 由 model 层注入，在文档多维表页面身份变化落盘后刷新文档树。
var OnDocumentTreeStructureReload func()

// 已认证的磁盘属性决定排序依赖，正文和图标等不影响顺序的修改保留已有目录快照。
func beginDocumentTreeWrite(box, documentPath string, before, after []byte, sizeChanged bool) func() {
	var previous, next struct {
		Properties map[string]string
	}
	if json.Unmarshal(before, &previous) != nil || json.Unmarshal(after, &next) != nil ||
		previous.Properties == nil || next.Properties == nil {
		return cache.BeginDocTreeMutation(box)
	}
	databaseChanged := false
	if OnDocumentTreeDatabaseWrite != nil &&
		(bytes.Contains(before, []byte(`"NodeAttributeView"`)) || bytes.Contains(after, []byte(`"NodeAttributeView"`))) {
		databaseChanged = OnDocumentTreeDatabaseWrite(box, documentPath, before, after)
	}
	changed := func(name string) bool { return previous.Properties[name] != next.Properties[name] }
	change := cache.DocTreeDocumentChange{
		Title: changed("title") || changed(treenode.DocumentTitleEmptyAttr), Updated: changed("updated"), Size: sizeChanged,
		Structure: changed("custom-hidden") || changed("custom-sy-subdoc-sort-mode") || databaseChanged,
	}
	finish := cache.BeginDocTreeDocumentMutation(box, documentPath, change)
	if !databaseChanged {
		return finish
	}
	return func() {
		finish()
		if OnDocumentTreeStructureReload != nil {
			OnDocumentTreeStructureReload()
		}
	}
}
