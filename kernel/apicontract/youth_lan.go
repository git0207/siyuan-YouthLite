// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package apicontract

// YouthLanServiceRequest 控制本机服务。status 只查询，start 和 restart 选择专用网卡，stop 关闭自启。
type YouthLanServiceRequest struct {
	Action  string `json:"action"`
	Adapter string `json:"adapter"`
	Auto    bool   `json:"auto"`
}

type YouthLanImportPairRequest struct {
	Content string `json:"content"`
}

type YouthLanSyncRequest struct {
	DecisionsJSON string `json:"decisionsJson"`
}

type YouthLanReadRecoveryRequest struct {
	Ticket string `json:"ticket"`
}
