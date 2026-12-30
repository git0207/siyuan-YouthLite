// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/88250/lute/ast"
	"github.com/siyuan-note/siyuan/kernel/av"
	"github.com/siyuan-note/siyuan/kernel/cache"
	"github.com/siyuan-note/siyuan/kernel/conf"
	"github.com/siyuan-note/siyuan/kernel/filesys"
	"github.com/siyuan-note/siyuan/kernel/treenode"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func TestDocTreeDatabaseDetection(t *testing.T) {
	const id = "20260718000001-abcdefg"
	root := &ast.Node{Type: ast.NodeDocument}
	root.AppendChild(&ast.Node{Type: ast.NodeParagraph})
	root.AppendChild(&ast.Node{Type: ast.NodeAttributeView, AttributeViewID: id})
	p := &ast.Node{Type: ast.NodeParagraph}
	p.AppendChild(&ast.Node{Type: ast.NodeTextMark, TextMarkType: "a", TextMarkAHref: "assets/source.csv"})
	root.AppendChild(p)
	if docTreeDatabaseID(root) != id {
		t.Fatal("single table with source CSV should be detected as database page")
	}
	p.AppendChild(&ast.Node{Type: ast.NodeText, Tokens: []byte("\u200b ")})
	if docTreeDatabaseID(root) != id {
		t.Fatal("zero-width whitespace should not disqualify database page")
	}
	p.AppendChild(&ast.Node{Type: ast.NodeText, Tokens: []byte("note")})
	if docTreeDatabaseID(root) != "" {
		t.Fatal("mixed page with body text must remain normal document")
	}
	p.Unlink()
	root.AppendChild(&ast.Node{Type: ast.NodeAttributeView, AttributeViewID: id})
	if docTreeDatabaseID(root) != "" {
		t.Fatal("page with multiple tables must remain normal document")
	}
	rows := docTreeBoundRows([]*av.Value{
		{Block: &av.ValueBlock{ID: id}},
		{IsDetached: true, Block: &av.ValueBlock{ID: "20260718000002-abcdefg"}},
		{},
		nil,
	})
	if len(rows) != 1 || !rows[id] {
		t.Fatalf("unexpected bound rows: %+v", rows)
	}
}

func makeTestDatabaseAV(avID string, boundDocIDs ...string) *av.AttributeView {
	blockKeyID := "20260718010000-key0001"
	viewID := "20260718010000-view001"
	values := make([]*av.Value, 0, len(boundDocIDs))
	itemIDs := make([]string, 0, len(boundDocIDs))
	for _, docID := range boundDocIDs {
		values = append(values, &av.Value{
			ID:      ast.NewNodeID(),
			KeyID:   blockKeyID,
			BlockID: docID,
			Type:    av.KeyTypeBlock,
			Block:   &av.ValueBlock{ID: docID, Content: docID},
		})
		itemIDs = append(itemIDs, docID)
	}
	table := av.NewLayoutTable()
	table.Columns = []*av.ViewTableColumn{{BaseField: &av.BaseField{ID: blockKeyID}}}
	return &av.AttributeView{
		ID:   avID,
		Spec: av.CurrentSpec,
		Name: "2023.09支出",
		KeyValues: []*av.KeyValues{
			{
				Key:    &av.Key{ID: blockKeyID, Name: "内容", Type: av.KeyTypeBlock},
				Values: values,
			},
		},
		Views: []*av.View{
			{
				ID:         viewID,
				Name:       "表格",
				LayoutType: av.LayoutTypeTable,
				Table:      table,
				ItemIDs:    itemIDs,
			},
		},
	}
}

func TestDocTreeRangeDatabasePageHidingAndTransitions(t *testing.T) {
	fixture := setupFileOperationTest(t)
	Conf.FileTree.Store(conf.NormalizeFileTree(conf.NewFileTree()))
	ctx := context.Background()
	access := DocTreeAccess{}

	dbDocID := "20260718080001-dbpage1"
	avID := "20260718080001-av00001"
	rowDocID := "20260718080002-row0001"
	nestedRowID := "20260718080003-nested1"
	normalChildID := "20260718080004-normal1"

	// 1. 创建多维表页面（含唯一数据库 + CSV 链接）及绑定记录子文档 + 嵌套孙文档
	dbTree := treenode.NewTree(fixture.box.ID, "/"+dbDocID+".sy", "/2023.09支出", "2023.09支出")
	dbTree.Root.AppendChild(&ast.Node{
		ID:                "20260718080001-avblk01",
		Type:              ast.NodeAttributeView,
		AttributeViewID:   avID,
		AttributeViewType: "table",
	})
	csvPara := &ast.Node{ID: "20260718080001-csvpar1", Type: ast.NodeParagraph}
	csvPara.AppendChild(&ast.Node{
		Type:                ast.NodeTextMark,
		TextMarkType:        "a",
		TextMarkAHref:       "assets/2023.09支出.csv",
		TextMarkTextContent: "2023.09支出",
	})
	dbTree.Root.AppendChild(csvPara)
	if _, err := filesys.WriteTree(dbTree); err != nil {
		t.Fatal(err)
	}
	treenode.UpsertBlockTree(dbTree)

	rowTree := treenode.NewTree(fixture.box.ID, "/"+dbDocID+"/"+rowDocID+".sy", "/2023.09支出/通勤", "通勤")
	if _, err := filesys.WriteTree(rowTree); err != nil {
		t.Fatal(err)
	}
	treenode.UpsertBlockTree(rowTree)

	nestedTree := treenode.NewTree(fixture.box.ID, "/"+dbDocID+"/"+rowDocID+"/"+nestedRowID+".sy", "/2023.09支出/通勤/地铁", "地铁")
	if _, err := filesys.WriteTree(nestedTree); err != nil {
		t.Fatal(err)
	}
	treenode.UpsertBlockTree(nestedTree)

	if err := av.SaveAttributeView(makeTestDatabaseAV(avID, rowDocID)); err != nil {
		t.Fatal(err)
	}
	cache.InvalidateDocTree(fixture.box.ID)

	// 验证顶层列表：dbDocID 标记为 IsDatabase=true，自定义 Icon 为空，SubFileCount=0（无展开箭头）
	findRootFile := func(id string) *File {
		t.Helper()
		batch, err := ListDocTreeRange(ctx, fixture.box.ID, "", 0, 50, "", access)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range batch.Files {
			if f.ID == id {
				return f
			}
		}
		t.Fatalf("doc %s not found in root batch", id)
		return nil
	}

	dbFile := findRootFile(dbDocID)
	if !dbFile.HasContent || !dbFile.IsDatabase || dbFile.Icon != "" || dbFile.SubFileCount != 0 {
		t.Fatalf("database page root entry mismatch: %+v", dbFile)
	}

	// 验证展开多维表页面时，绑定记录被隐藏
	children, err := ListDocTreeRange(ctx, fixture.box.ID, dbDocID, 0, 50, "", access)
	if err != nil {
		t.Fatal(err)
	}
	if children.Total != 0 || len(children.Files) != 0 {
		t.Fatalf("bound rows should be hidden, got %+v", children.Files)
	}

	// 验证 LocateDocTreeItem 定位隐藏记录及嵌套孙记录时，均回落到可见的多维表页面
	for _, hiddenID := range []string{rowDocID, nestedRowID} {
		steps, locErr := LocateDocTreeItem(ctx, fixture.box.ID, hiddenID, access)
		if locErr != nil {
			t.Fatalf("locate hidden row %s failed: %v", hiddenID, locErr)
		}
		if len(steps) != 1 || steps[0].ID != dbDocID {
			t.Fatalf("locate hidden row %s: got %+v, want [%s]", hiddenID, steps, dbDocID)
		}
	}

	// 2. 在多维表页面下新建普通子文档「本月消费分析」：应仅显示普通子文档，SubFileCount=1，仍保留 IsDatabase=true
	normalTree := treenode.NewTree(fixture.box.ID, "/"+dbDocID+"/"+normalChildID+".sy", "/2023.09支出/本月消费分析", "本月消费分析")
	if _, err := filesys.WriteTree(normalTree); err != nil {
		t.Fatal(err)
	}
	treenode.UpsertBlockTree(normalTree)

	dbFile = findRootFile(dbDocID)
	if !dbFile.IsDatabase || dbFile.SubFileCount != 1 {
		t.Fatalf("database page with 1 normal child mismatch: %+v", dbFile)
	}
	children, err = ListDocTreeRange(ctx, fixture.box.ID, dbDocID, 0, 50, "", access)
	if err != nil {
		t.Fatal(err)
	}
	if children.Total != 1 || len(children.Files) != 1 || children.Files[0].ID != normalChildID || children.Files[0].HasContent {
		t.Fatalf("expected only normal child visible, got %+v", children.Files)
	}

	// 3. 置顶多维表页面：置顶也显示 IsDatabase=true 且 SubFileCount 排除绑定记录
	if err := UpdatePinnedDocs([]string{dbDocID}, "pin", "", false); err != nil {
		t.Fatal(err)
	}
	pinned, err := GetPinnedDocs()
	if err != nil {
		t.Fatal(err)
	}
	if len(pinned) != 1 || pinned[0].ID != dbDocID || !pinned[0].IsDatabase || !pinned[0].HasContent || pinned[0].SubFileCount != 1 {
		t.Fatalf("pinned database doc mismatch: %+v", pinned)
	}

	// 3.1 GetDocsInfo 与 GetRecentDocs 同样返回独立多维表标记，供聚合首页与最近文档区分图标
	docsInfo := GetDocsInfo([]string{dbDocID, normalChildID}, false, false)
	if len(docsInfo) != 2 || docsInfo[0].ID != dbDocID || !docsInfo[0].IsDatabase || !docsInfo[0].HasContent || docsInfo[1].HasContent || docsInfo[1].ID != normalChildID || docsInfo[1].IsDatabase {
		t.Fatalf("GetDocsInfo database flags mismatch: %+v", docsInfo)
	}
	if err := UpdateRecentDocViewTime(dbDocID); err != nil {
		t.Fatal(err)
	}
	if err := UpdateRecentDocViewTime(normalChildID); err != nil {
		t.Fatal(err)
	}
	recentDocs, err := GetRecentDocs("viewedAt")
	if err != nil {
		t.Fatal(err)
	}
	recentFlags := map[string]bool{}
	for _, doc := range recentDocs {
		recentFlags[doc.RootID] = doc.IsDatabase
		if doc.HasContent != (doc.RootID == dbDocID) {
			t.Fatalf("recent content mismatch: %+v", doc)
		}
	}
	if !recentFlags[dbDocID] || recentFlags[normalChildID] {
		t.Fatalf("GetRecentDocs database flags mismatch: %+v", recentDocs)
	}

	// 4. 多维表清空所有记录 / 解除绑定：仍保留 IsDatabase=true，原记录子文档恢复文档树可见
	if err := av.SaveAttributeView(makeTestDatabaseAV(avID)); err != nil {
		t.Fatal(err)
	}
	dbFile = findRootFile(dbDocID)
	if !dbFile.IsDatabase || dbFile.SubFileCount != 2 {
		t.Fatalf("empty database page should retain icon and show unbound docs: %+v", dbFile)
	}

	// 重新绑定后再测试转为混合页面（增加正文段落）：恢复普通文档展示
	if err := av.SaveAttributeView(makeTestDatabaseAV(avID, rowDocID)); err != nil {
		t.Fatal(err)
	}
	bodyPara := &ast.Node{ID: "20260718080005-body001", Type: ast.NodeParagraph}
	bodyPara.AppendChild(&ast.Node{Type: ast.NodeText, Tokens: []byte("本月开销总结")})
	dbTree.Root.AppendChild(bodyPara)
	if _, err := filesys.WriteTree(dbTree); err != nil {
		t.Fatal(err)
	}
	dbFile = findRootFile(dbDocID)
	if dbFile.IsDatabase || dbFile.SubFileCount != 2 {
		t.Fatalf("mixed page should revert to normal doc and show all children: %+v", dbFile)
	}

	// 5. 移除正文恢复多维表页，随后损坏 AV 文件验证 fail-open（优先保留文档可见性）
	bodyPara.Unlink()
	if _, err := filesys.WriteTree(dbTree); err != nil {
		t.Fatal(err)
	}
	dbFile = findRootFile(dbDocID)
	if !dbFile.IsDatabase || dbFile.SubFileCount != 1 {
		t.Fatalf("restored database page mismatch: %+v", dbFile)
	}

	avPath := filepath.Join(util.DataDir, "storage", "av", avID+".json")
	if err := os.WriteFile(avPath, []byte("{corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	cache.ClearAVCache()
	invalidateDocTreeDatabaseCache(fixture.box.ID, "")
	cache.InvalidateDocTree(fixture.box.ID)
	dbFile = findRootFile(dbDocID)
	if dbFile.IsDatabase || dbFile.SubFileCount != 2 {
		t.Fatalf("corrupted database should fail open and keep all docs visible: %+v", dbFile)
	}
}

func TestDocTreePageContent(t *testing.T) {
	root := &ast.Node{Type: ast.NodeDocument}
	root.SetIALAttr("title", "title")
	para := &ast.Node{Type: ast.NodeParagraph}
	root.AppendChild(para)
	root.AppendChild(&ast.Node{Type: ast.NodeParagraph})
	para.AppendChild(&ast.Node{Type: ast.NodeText, Tokens: []byte(" \u200b\n")})
	para.AppendChild(&ast.Node{Type: ast.NodeBr})
	if docTreeHasContent(root) {
		t.Fatal("title and blank lines counted as content")
	}
	for _, n := range []*ast.Node{{Type: ast.NodeText, Tokens: []byte("note")}, {Type: ast.NodeImage}, {Type: ast.NodeTextMark, TextMarkType: "block-ref"}} {
		para.AppendChild(n)
		if !docTreeHasContent(root) {
			t.Fatal(n.Type)
		}
		n.Unlink()
	}
	for _, typ := range []ast.NodeType{ast.NodeTable, ast.NodeAttributeView, ast.NodeCodeBlock, ast.NodeList} {
		n := &ast.Node{Type: typ}
		root.AppendChild(n)
		if !docTreeHasContent(root) {
			t.Fatal(typ)
		}
		n.Unlink()
	}
}

func TestDocTreePageContentTransitions(t *testing.T) {
	fixture := setupFileOperationTest(t)
	box := fixture.box.ID
	const id = "20260718080005-content"
	tree := treenode.NewTree(box, "/"+id+".sy", "/Title", "Title")
	original := filesys.OnDocumentTreeStructureReload
	t.Cleanup(func() { filesys.OnDocumentTreeStructureReload = original })
	changes := 0
	filesys.OnDocumentTreeStructureReload = func(b, p string) {
		if b == box && p == tree.Path {
			changes++
		}
		original(b, p)
	}
	check := func(want bool, events int) {
		t.Helper()
		if _, err := filesys.WriteTree(tree); err != nil {
			t.Fatal(err)
		}
		treenode.UpsertBlockTree(tree)
		page, err := ListDocTreeRange(context.Background(), box, "", 0, 50, "", DocTreeAccess{})
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range page.Files {
			if file.ID != id {
				continue
			}
			if file.HasContent != want || file.SubFileCount != 0 || changes != events {
				t.Fatalf("content=%v children=%d events=%d want=%v/%d", file.HasContent, file.SubFileCount, changes, want, events)
			}
			return
		}
		t.Fatal("missing page")
	}
	check(false, 0)
	para := &ast.Node{Type: ast.NodeParagraph, ID: "20260718080006-paragra"}
	text := &ast.Node{Type: ast.NodeText, Tokens: []byte("first")}
	para.AppendChild(text)
	tree.Root.AppendChild(para)
	check(true, 1)
	text.Tokens = []byte("second")
	check(true, 1)
	para.Unlink()
	check(false, 2)
}
