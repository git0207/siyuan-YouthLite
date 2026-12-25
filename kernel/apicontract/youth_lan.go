// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package apicontract

type YouthLanImportPairRequest struct {
	Content string `json:"content"`
}

type YouthLanSyncRequest struct {
	DecisionsJSON string `json:"decisionsJson"`
}

type YouthLanReadRecoveryRequest struct {
	Ticket string `json:"ticket"`
}
