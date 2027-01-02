// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package sql

import (
	"fmt"
	"testing"

	"github.com/siyuan-note/siyuan/kernel/treenode"
	"github.com/siyuan-note/siyuan/kernel/util"
)

func TestChildPageRef(t *testing.T) {
	d, box := useEncryptedQueryTestDB(t)
	previous := db
	db = d
	t.Cleanup(func() { db = previous })
	const parent = "20260301000000-parent1"
	const child = "20260301000001-child01"
	const block = "20260301120000-entry01"
	const marker = block + ":" + child
	engine := util.NewLute()
	tree := engine.BlockDOM2Tree(`<div data-node-id="` + block + `" data-type="NodeParagraph" class="p" custom-sy-child-page="` + marker + `"><div contenteditable="true"><span data-type="block-ref" data-id="` + child + `" data-subtype="d">Title</span></div><div class="protyle-attr" contenteditable="false"></div></div>`)
	p := tree.Root.FirstChild
	if p.IALAttr("custom-sy-child-page") != marker {
		t.Fatal(treenode.IALStr(p))
	}
	md := treenode.ExportNodeStdMd(p, engine)
	ref := treenode.ExportNodeStdMd(p.FirstChild, engine)
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := d.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	path := "/" + parent + ".sy"
	target := "/" + parent + "/" + child + ".sy"
	exec("INSERT INTO blocks(id,root_id,type,box,path) VALUES(?,?,'d',?,?)", child, child, box, target)
	exec("INSERT INTO blocks(id,root_id,parent_id,type,box,path,markdown,ial) VALUES(?,?,?,'p',?,?,?,?)", block, parent, parent, box, path, md, treenode.IALStr(p))
	exec("INSERT INTO refs(def_block_id,def_block_root_id,def_block_path,block_id,root_id,box,path,markdown,type) VALUES(?,?,?,?,?,?,?,?,'textmark')", child, child, target, block, parent, box, path, ref)
	check := func(want int) {
		t.Helper()
		counts, e := QueryDocTreeRefCounts([]string{child}, []string{box}, nil)
		if e != nil {
			t.Fatal(e)
		}
		for name, got := range map[string]int{
			"range":     counts[child],
			"root":      QueryRootChildrenRefCountInBox(child, box)[child],
			"search":    QueryRefCountInBox([]string{child}, box)[child],
			"ids":       len(QueryRefIDsByDefIDInBox(child, true, box)),
			"defs":      len(QueryChildRefDefIDsByRootDefIDInBox(child, box)),
			"backlinks": len(QueryBacklinksInBox(child, true, box)),
		} {
			if got != want {
				t.Fatalf("%s = %d, want %d", name, got, want)
			}
		}
	}
	check(0)
	exec("UPDATE blocks SET markdown='see ' || markdown WHERE id=?", block)
	check(1)
	exec("UPDATE blocks SET markdown=? WHERE id=?", md, block)
	exec("UPDATE blocks SET path='/another.sy' WHERE id=?", child)
	check(1)
	exec("UPDATE blocks SET path=? WHERE id=?", target, child)
	exec("UPDATE blocks SET ial='' WHERE id=?", block)
	check(1)
	for i := 2; i <= 3; i++ {
		id := fmt.Sprintf("2026030100000%d-child0%d", i, i)
		exec("INSERT INTO blocks(id,root_id,type,box,path) VALUES(?,?,'d',?,?)", id, id, box, "/"+parent+"/"+id+".sy")
		exec("INSERT INTO blocks(id,root_id,parent_id,type,box,path,markdown) VALUES(?,?,?,'p',?,?,?)", fmt.Sprintf("20260301120000-entry0%d", i), parent, parent, box, path, "(("+id+" 'Title'))")
	}
	check(0)
	exec("UPDATE blocks SET ial=? WHERE id=?", "{: custom-sy-child-page=\"20260301000001-copied1:"+child+"\"}", block)
	check(1)
	legacy := "20260301000001-legacy1"
	exec("UPDATE blocks SET id=?,ial='' WHERE id=?", legacy, block)
	exec("UPDATE refs SET block_id=?", legacy)
	check(0)
	// 导入的账本把多维表入口放在月份标题下，索引中的段落父块为标题。
	const heading = "20260301000001-heading"
	exec("INSERT INTO blocks(id,root_id,parent_id,type,box,path) VALUES(?,?,?,'h',?,?)", heading, parent, parent, box, path)
	exec("UPDATE blocks SET parent_id=? WHERE id=?", heading, legacy)
	check(1)
	exec("INSERT INTO blocks(id,root_id,parent_id,type,box,path) VALUES(?,?,?,'av',?,?)", "20260301000001-avblock", child, child, box, target)
	check(0)
	exec("UPDATE blocks SET id=? WHERE id=?", block, legacy)
	exec("UPDATE refs SET block_id=?", block)
	check(1)
	exec("UPDATE blocks SET id=? WHERE id=?", legacy, block)
	exec("UPDATE refs SET block_id=?", legacy)
	exec("UPDATE blocks SET type='l' WHERE id=?", heading)
	check(1)
	exec("UPDATE blocks SET type='h' WHERE id=?", heading)
	exec("UPDATE blocks SET ial=? WHERE id=?", "{: custom-sy-child-page=\""+marker+"\"}", legacy)
	check(1)
	exec("UPDATE blocks SET ial='' WHERE id=?", legacy)
	exec("UPDATE blocks SET markdown=? WHERE id=?", "(("+child+" \"Title\"))", legacy)
	exec("UPDATE refs SET markdown=?", "(("+child+" \"Title\"))")
	check(1)
}
