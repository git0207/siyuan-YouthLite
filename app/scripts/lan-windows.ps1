$ErrorActionPreference = 'Stop'
$kernel = Join-Path $PSScriptRoot 'kernel\SiYuan-Kernel.exe'
$store = Join-Path $env:LOCALAPPDATA 'YouthLite\LAN21'

function Get-LedgerRowText {
    param($Document, [string]$Row)
    $parts = @()
    foreach ($column in $Document.keyValues) {
        $kind = [string]$column.key.type
        $name = [string]$column.key.name
        $cell = @($column.values | Where-Object { $_.blockID -eq $Row }) | Select-Object -First 1
        if (!$cell) { $parts += ($name + '=空'); continue }
        switch ($kind) {
            'block' { $text = [string]$cell.block.content }
            'number' { $text = [string]$cell.number.content }
            'text' { $text = [string]$cell.text.content }
            'date' {
                if ($cell.date.isNotEmpty) {
                    $text = [DateTimeOffset]::FromUnixTimeMilliseconds([long]$cell.date.content).ToLocalTime().ToString('yyyy-MM-dd')
                } else { $text = '空' }
            }
            'select' { $text = (@($cell.mSelect) | ForEach-Object { [string]$_.content }) -join '、' }
            'checkbox' { if ($cell.checkbox.checked) { $text = '是' } else { $text = '否' } }
            default { $text = ($cell | ConvertTo-Json -Depth 4 -Compress) }
        }
        $parts += ($name + '=' + $text)
    }
    return ($parts -join '；')
}

function Read-SyncResult {
    param($Output)
    $line = @($Output) | Where-Object { $_ -and $_.TrimStart().StartsWith('{') } | Select-Object -First 1
    if (!$line) { return $null }
    return ($line | ConvertFrom-Json)
}

Write-Host '思源笔记 21  局域网同步'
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
        $syncArgs = @('lan', 'sync', '--workspace', $ws, '--pair', $pair)
        $out = & $kernel @syncArgs
        $code = $LASTEXITCODE
        $result = Read-SyncResult $out
        $blocked = @($result.Blocked | Where-Object { $_ })
        if ($blocked.Count -gt 0) {
            Write-Host ''
            Write-Host ('发现 ' + $blocked.Count + ' 个账本有冲突记录，同步已暂停，本机账本文件尚未改动。')
            $choices = @()
            foreach ($conflict in $blocked) {
                Write-Host ''
                Write-Host ('账本 ' + [string]$conflict.Path)
                $folder = [string]$conflict.Backup
                $baseDoc = [IO.File]::ReadAllText((Join-Path $folder 'base.json'), [Text.Encoding]::UTF8) | ConvertFrom-Json
                $localDoc = [IO.File]::ReadAllText((Join-Path $folder 'local.json'), [Text.Encoding]::UTF8) | ConvertFrom-Json
                $remoteDoc = [IO.File]::ReadAllText((Join-Path $folder 'remote.json'), [Text.Encoding]::UTF8) | ConvertFrom-Json
                foreach ($row in @($conflict.Rows)) {
                    Write-Host ('  记录 ' + [string]$row)
                    Write-Host ('    上次同步  ' + (Get-LedgerRowText $baseDoc ([string]$row)))
                    Write-Host ('    本机      ' + (Get-LedgerRowText $localDoc ([string]$row)))
                    Write-Host ('    对端      ' + (Get-LedgerRowText $remoteDoc ([string]$row)))
                }
                Write-Host ('  三份完整备份：' + $folder)
                Write-Host '  只对冲突记录采用所选版本，双方其他不冲突的新增和修改仍会合并。'
                $answer = Read-Host '请选择冲突记录采用的版本：1 本机 / 2 对端 / 其他 取消'
                if ($answer -eq '1') { $choices += ('local:' + [string]$conflict.Ticket) }
                elseif ($answer -eq '2') { $choices += ('remote:' + [string]$conflict.Ticket) }
                else { Write-Host '已取消，本机账本文件没有改动。'; exit 1 }
            }
            foreach ($choice in $choices) { $syncArgs += @('--resolve', $choice) }
            $out = & $kernel @syncArgs
            $code = $LASTEXITCODE
            $result = Read-SyncResult $out
            $blocked = @($result.Blocked | Where-Object { $_ })
            if ($blocked.Count -gt 0 -or !$result) {
                Write-Host '本次选择未能完成同步。请重新运行同步，按提示再次选择。'
                exit 2
            }
        }
        if (!$result) {
            Write-Host ('同步命令未返回结果，退出代码 ' + $code)
            exit 1
        }
        if ($code -ne 0) {
            Write-Host ('同步未完成，退出代码 ' + $code)
            exit $code
        }
        Write-Host '本轮上传字节' $result.Uploaded '下载字节' $result.Downloaded '本地更新' $result.Upserts '本地删除' $result.Removes
        if (@($result.Merged | Where-Object { $_ }).Count) {
            Write-Host '已自动按行合并账本' $result.Merged
        }
        if (@($result.Conflicts | Where-Object { $_ }).Count) {
            Write-Host '发生文档或附件冲突，请先检查历史记录' $result.Conflicts
            exit 2
        }
        Write-Host '本工作空间同步完成'
    }
    '3' { exit 0 }
    default { exit 1 }
}
