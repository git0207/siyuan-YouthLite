$ErrorActionPreference = 'Stop'
$kernel = Join-Path $PSScriptRoot 'kernel\SiYuan-Kernel.exe'
$store = Join-Path $env:LOCALAPPDATA 'YouthLite\LAN20'
Write-Host '思源笔记 20  局域网同步'
Write-Host '1  启动本机同步服务'
Write-Host '2  手动同步一个已关闭的测试工作空间'
Write-Host '3  退出'
switch (Read-Host '请选择 1、2 或 3') {
    '1' {
        Write-Host '仅在可信局域网中使用。保持此窗口开启，按 Ctrl+C 停止。'
        Write-Host '配对文件含访问凭据及仓库密钥，请勿公开或放入笔记目录。'
        $ip = Read-Host '输入本机局域网 IPv4 地址，回车仅限本机'
        if (!$ip) { $ip = '127.0.0.1' }
        & $kernel lan serve --store $store --listen ($ip + ':19420')
        exit $LASTEXITCODE
    }
    '2' {
        Write-Host '请先退出对应的思源工作空间。同步会传播删除，首次使用请备份。'
        Write-Host '先同步来源端，再同步接收端，最后回到来源端再同步一次。'
        $ws = (Read-Host '输入测试工作空间完整路径').Trim('"')
        if (!$ws) { exit 1 }
        $pair = (Read-Host '输入配对文件完整路径，回车使用本机服务').Trim('"')
        if (!$pair) { $pair = Join-Path $store 'pair.json' }
        if (!(Test-Path -LiteralPath $pair -PathType Leaf)) {
            Write-Host '未找到配对文件，请先启动服务'
            exit 1
        }
        if ((Read-Host '确认同步请输入 YES') -cne 'YES') { exit 1 }
        $out = & $kernel lan sync --workspace $ws --pair $pair
        if ($LASTEXITCODE) { exit $LASTEXITCODE }
        $r = $out | ConvertFrom-Json
        Write-Host '本轮上传字节' $r.Uploaded '下载字节' $r.Downloaded '本地更新' $r.Upserts '本地删除' $r.Removes
        if ($r.Conflicts.Count) {
            Write-Host '发生冲突，请先检查历史记录' $r.Conflicts
            exit 2
        }
        Write-Host '本工作空间同步完成'
    }
    '3' { exit 0 }
    default { exit 1 }
}
