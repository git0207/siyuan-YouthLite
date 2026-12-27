// SiYuan - https://github.com/siyuan-note/siyuan
// Copyright (c) 2020-present, b3log.org
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"github.com/gin-gonic/gin"
	"github.com/siyuan-note/siyuan/kernel/apicontract"
	"github.com/siyuan-note/siyuan/kernel/model"
)

var youthCloudBackupStatus = contractHandler(apicontract.YouthCloudBackupStatus, func(c *gin.Context, request apicontract.EmptyRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupStatusDesktop())
})

var youthCloudBackupTest = contractHandler(apicontract.YouthCloudBackupTest, func(c *gin.Context, request apicontract.YouthCloudBackupConfigRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupTestConnectionDesktop(model.CloudBackupConfigInput{
		Region:          request.Region,
		Endpoint:        request.Endpoint,
		Bucket:          request.Bucket,
		AccessKeyID:     request.AccessKeyID,
		AccessKeySecret: request.AccessKeySecret,
		KeyPrefix:       request.KeyPrefix,
		RepoID:          request.RepoID,
	}))
})

var youthCloudBackupConfigure = contractHandler(apicontract.YouthCloudBackupConfigure, func(c *gin.Context, request apicontract.YouthCloudBackupConfigRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupConfigureDesktop(model.CloudBackupConfigInput{
		Region:          request.Region,
		Endpoint:        request.Endpoint,
		Bucket:          request.Bucket,
		AccessKeyID:     request.AccessKeyID,
		AccessKeySecret: request.AccessKeySecret,
		KeyPrefix:       request.KeyPrefix,
		RepoID:          request.RepoID,
		Passphrase:      request.Passphrase,
		RecoveryKey:     request.RecoveryKey,
	}))
})

var youthCloudBackupStart = contractHandler(apicontract.YouthCloudBackupStart, func(c *gin.Context, request apicontract.YouthCloudBackupStartRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupStartDesktop(request.Memo, request.FullCheck, request.Force))
})

var youthCloudBackupExportRecovery = contractHandler(apicontract.YouthCloudBackupExportRecovery, func(c *gin.Context, request apicontract.YouthCloudBackupExportRecoveryRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupExportRecoveryKeyDesktop(request.TargetPath))
})

var youthCloudBackupSnapshots = contractHandler(apicontract.YouthCloudBackupSnapshots, func(c *gin.Context, request apicontract.YouthCloudBackupSnapshotsRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupListSnapshotsDesktop(request.DeviceFilter))
})

var youthCloudRetention = contractHandler(apicontract.YouthCloudRetention, func(c *gin.Context, request apicontract.YouthCloudRetentionRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudRetentionDesktop(request.Payload))
})

var youthCloudBackupRestoreStart = contractHandler(apicontract.YouthCloudBackupRestoreStart, func(c *gin.Context, request apicontract.YouthCloudBackupRestoreRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupRestoreStartDesktop(model.CloudBackupRestoreInput{
		DeviceID:    request.DeviceID,
		SnapshotID:  request.SnapshotID,
		TargetDir:   request.TargetDir,
		Passphrase:  request.Passphrase,
		RecoveryKey: request.RecoveryKey,
	}))
})

var youthCloudBackupClearIsolation = contractHandler(apicontract.YouthCloudBackupClearIsolation, func(c *gin.Context, request apicontract.YouthCloudBackupClearIsolationRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端备份"}`)
	}
	return apicontract.Success(model.CloudBackupClearLANIsolationDesktop(request.Confirm))
})

var youthOSSSyncStatus = contractHandler(apicontract.YouthOSSSyncStatus, func(c *gin.Context, request apicontract.EmptyRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"ok":false,"error":"仅允许在本机管理云端同步"}`)
	}
	return apicontract.Success(model.OSSSyncStatusDesktop())
})

var youthOSSSyncRun = contractHandler(apicontract.YouthOSSSyncRun, func(c *gin.Context, request apicontract.YouthOSSSyncRunRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"Error":"仅允许在本机执行云端同步"}`)
	}
	return apicontract.Success(model.OSSSyncRunDesktop(request.DecisionsJSON))
})

var youthOSSSyncReadRecovery = contractHandler(apicontract.YouthOSSSyncReadRecovery, func(c *gin.Context, request apicontract.YouthOSSSyncReadRecoveryRequest) apicontract.Response[string] {
	if !model.IsLocalRequest(c) {
		return apicontract.Success(`{"Error":"仅允许在本机查看同步冲突备份"}`)
	}
	return apicontract.Success(model.OSSSyncReadRecoveryDesktop(request.Ticket))
})
