// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"github.com/gin-gonic/gin"
	"github.com/siyuan-note/siyuan/kernel/apicontract"
	"github.com/siyuan-note/siyuan/kernel/model"
)

var youthLanPairStatus = contractHandler(apicontract.YouthLanPairStatus, func(c *gin.Context, request apicontract.EmptyRequest) apicontract.Response[string] {
	return apicontract.Success(model.LANPairStatusDesktop())
})

var youthLanImportPair = contractHandler(apicontract.YouthLanImportPair, func(c *gin.Context, request apicontract.YouthLanImportPairRequest) apicontract.Response[string] {
	return apicontract.Success(model.LANImportPairDesktop(request.Content))
})

var youthLanSync = contractHandler(apicontract.YouthLanSync, func(c *gin.Context, request apicontract.YouthLanSyncRequest) apicontract.Response[string] {
	return apicontract.Success(model.LANSyncWorkspaceDesktop(request.DecisionsJSON))
})

var youthLanReadRecovery = contractHandler(apicontract.YouthLanReadRecovery, func(c *gin.Context, request apicontract.YouthLanReadRecoveryRequest) apicontract.Response[string] {
	return apicontract.Success(model.LANReadRecoveryDesktop(request.Ticket))
})
