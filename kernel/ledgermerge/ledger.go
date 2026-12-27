// SPDX-License-Identifier: AGPL-3.0-or-later

package ledgermerge

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
)

// 以行 ID 关联各列的单元格和视图成员关系。未识别的字段原样保留并参与结构比较。
type ledger struct {
	doc   map[string]any
	rows  map[string]map[int]any
	lists []ledgerList
}

type ledgerList struct {
	parent    map[string]any
	key       string
	signature string
	ids       []string
}

var errLayout = errors.New("incompatible database schema, view layout or row IDs")

func readLedger(raw []byte) (*ledger, error) {
	l := &ledger{rows: make(map[string]map[int]any)}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !json.Valid(raw) || d.Decode(&l.doc) != nil {
		return nil, errLayout
	}
	cols, _ := l.doc["keyValues"].([]any)
	views, _ := l.doc["views"].([]any)
	if len(cols) == 0 || len(views) == 0 {
		return nil, errLayout
	}
	primary := -1
	for i, c := range cols {
		col, _ := c.(map[string]any)
		key, _ := col["key"].(map[string]any)
		if key == nil {
			return nil, errLayout
		}
		if key["type"] == "block" {
			if primary >= 0 {
				return nil, errLayout
			}
			primary = i
		}
		if !l.takeList(col, "values") {
			return nil, errLayout
		}
	}
	if primary < 0 {
		return nil, errLayout
	}
	for _, v := range views {
		view, _ := v.(map[string]any)
		if view == nil || !l.takeList(view, "itemIds") {
			return nil, errLayout
		}
		// 重新计算分组的时间戳在每次插入后都会变化。
		delete(view, "groupCreated")
		groups, _ := view["groups"].([]any)
		for _, g := range groups {
			group, _ := g.(map[string]any)
			if group == nil || !l.takeList(group, "groupItemIds") {
				return nil, errLayout
			}
		}
	}
	for _, row := range l.rows {
		if row[primary] == nil {
			return nil, errLayout
		}
	}
	return l, nil
}

func (l *ledger) takeList(parent map[string]any, key string) bool {
	list := ledgerList{parent: parent, key: key, signature: listSignature(parent, key)}
	values, ok := parent[key].([]any)
	if !ok && parent[key] != nil {
		return false
	}
	for _, v := range values {
		id, _ := v.(string)
		if key == "values" {
			cell, _ := v.(map[string]any)
			id, _ = cell["blockID"].(string)
		}
		if id == "" {
			return false
		}
		if l.rows[id] == nil {
			l.rows[id] = map[int]any{}
		}
		if l.rows[id][len(l.lists)] != nil {
			return false
		}
		l.rows[id][len(l.lists)] = v
		list.ids = append(list.ids, id)
	}
	delete(parent, key)
	l.lists = append(l.lists, list)
	return true
}

// listSignature 标识一个可合并列表所属的列、视图或分组。保存这些归属的集合和顺序必须一致，
// 否则行数据的索引无法安全对应。字段显示格式、视图列宽和列显隐等不改变集合的元数据可以独立合并。
func listSignature(parent map[string]any, key string) string {
	signature := key
	if key == "values" {
		if keyMeta, ok := parent["key"].(map[string]any); ok {
			if id, ok := keyMeta["id"].(string); ok {
				return signature + ":" + id
			}
		}
	}
	if id, ok := parent["id"].(string); ok {
		signature += ":" + id
	}
	return signature
}

func sameLedgerShape(a, b *ledger) bool {
	if len(a.lists) != len(b.lists) {
		return false
	}
	for i := range a.lists {
		if a.lists[i].key != b.lists[i].key || a.lists[i].signature != b.lists[i].signature {
			return false
		}
	}
	return true
}

// 两端同改一行时保留整行语义，拒绝把一端的金额与另一端的日期拼成新交易。
func mergeLedger(base, local, remote []byte, prefer string) ([]byte, []string, error) {
	b, err := readLedger(base)
	if err != nil {
		return nil, nil, err
	}
	l, err := readLedger(local)
	if err != nil {
		return nil, nil, err
	}
	r, err := readLedger(remote)
	if err != nil {
		return nil, nil, err
	}
	// 字段格式、视图列显隐等只改元数据、不改列/视图/分组归属的设置，是常见的独立修改，
	// 不应阻止另一端的行数据合并。只有一端改元数据时采用该端；两端改成同一份时也采用；
	// 两端改成不同版本时仍拒绝合并，避免丢弃其中一端的设置。
	owner := l
	switch {
	case reflect.DeepEqual(l.doc, r.doc):
		owner = l
	case reflect.DeepEqual(l.doc, b.doc):
		owner = r
	case reflect.DeepEqual(r.doc, b.doc):
		owner = l
	default:
		return nil, nil, errLayout
	}
	if !sameLedgerShape(b, l) || !sameLedgerShape(b, r) {
		return nil, nil, errLayout
	}
	chosen := make(map[string]map[int]any)
	for _, src := range []*ledger{b, l, r} {
		for id := range src.rows {
			chosen[id] = nil
		}
	}
	var conflicts []string
	for id := range chosen {
		old, left, right := b.rows[id], l.rows[id], r.rows[id]
		switch {
		case reflect.DeepEqual(left, right) || reflect.DeepEqual(right, old):
			chosen[id] = left
		case reflect.DeepEqual(left, old):
			chosen[id] = right
		default:
			conflicts = append(conflicts, id)
			if prefer == "local" {
				chosen[id] = left
			} else if prefer == "remote" {
				chosen[id] = right
			}
		}
	}
	sort.Strings(conflicts)
	if len(conflicts) > 0 && prefer != "local" && prefer != "remote" {
		return nil, conflicts, nil
	}
	for i, list := range owner.lists {
		// 已有条目两端同时重排时无法推断用户意图。
		if list.key != "values" && (!sameRelativeOrder(b.lists[i].ids, l.lists[i].ids) || !sameRelativeOrder(b.lists[i].ids, r.lists[i].ids)) {
			return nil, nil, errLayout
		}
		values := make([]any, 0, len(chosen))
		for _, ids := range [][]string{l.lists[i].ids, r.lists[i].ids} {
			for _, id := range ids {
				if value := chosen[id][i]; value != nil {
					values = append(values, value)
					delete(chosen[id], i)
				}
			}
		}
		list.parent[list.key] = values
	}
	data, err := json.Marshal(owner.doc)
	return data, conflicts, err
}

func sameRelativeOrder(base, ids []string) bool {
	order := make(map[string]int, len(base))
	for i, id := range base {
		order[id] = i
	}
	last := -1
	for _, id := range ids {
		if i, ok := order[id]; ok {
			if i <= last {
				return false
			}
			last = i
		}
	}
	return true
}
