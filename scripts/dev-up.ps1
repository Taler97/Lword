# dev-up.ps1 —— 一键拉起 srs-service + train-service（本地真库联调）
#
# 用法（在仓库根目录）：
#   powershell -ExecutionPolicy Bypass -File scripts\dev-up.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\dev-up.ps1 -TrainDsn ""        # 只起 srs，train 不连库（参数在内存）
#   powershell -ExecutionPolicy Bypass -File scripts\dev-up.ps1 -SkipTrain           # 只起 srs-service
#
# 前置：PostgreSQL 已建 svc_srs / svc_train 库并灌过 baseline + seeds（见 docs/historyDesign/08 本机落地实录）
#
# 环境变量（有默认值，可先 export 再跑）：
#   SRS_DATABASE_URL / TRAIN_DATABASE_URL  库连接串
#   DSH_PYTHON                              Python 解释器（默认 python）
# 注意：本文件必须保存为 UTF-8 with BOM —— PowerShell 5.1 无 BOM 时会按 ANSI 解码中文注释，直接语法错误。

param(
    [string]$SrsPort = "8003",
    [string]$TrainPort = "8005",
    [string]$SrsDsn = $env:SRS_DATABASE_URL,
    [string]$TrainDsn = $env:TRAIN_DATABASE_URL,
    [switch]$SkipTrain
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$python = if ($env:DSH_PYTHON) { $env:DSH_PYTHON } else { "python" }
$site = (& $python -c "import site; print(site.getsitepackages()[0])").Trim()

function Test-Port([int]$port) {
    $c = Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue
    return [bool]$c
}

function Wait-Health([string]$url, [int]$seconds = 20) {
    $deadline = (Get-Date).AddSeconds($seconds)
    while ((Get-Date) -lt $deadline) {
        try {
            $r = Invoke-RestMethod -Uri $url -TimeoutSec 3
            if ($r.code -eq 0) { return $true }
        } catch { }
        Start-Sleep -Milliseconds 500
    }
    return $false
}

if ([string]::IsNullOrWhiteSpace($SrsDsn)) {
    $SrsDsn = "postgresql://svc_srs:devpass2026@127.0.0.1:5432/svc_srs"
}
if ([string]::IsNullOrWhiteSpace($TrainDsn)) {
    $TrainDsn = "postgresql://svc_train:devpass2026@127.0.0.1:5432/svc_train"
}

Write-Host "== retain-the-word dev up ==" -ForegroundColor Cyan

if (Test-Port ([int]$SrsPort)) {
    Write-Host "srs-service 已在 :$SrsPort 监听，跳过启动" -ForegroundColor Yellow
} else {
    $env:SRS_DATABASE_URL = $SrsDsn
    $env:SRS_INSECURE_DEV_AUTH = "true"
    $env:SRS_TRAIN_SERVICE_URL = "http://127.0.0.1:$TrainPort"
    $env:PYTHONPATH = "$site;$root\services\srs-service"
    Start-Process -FilePath $python -WindowStyle Hidden -WorkingDirectory "$root\services\srs-service" `
        -ArgumentList "-m", "uvicorn", "app.main:app", "--port", "$SrsPort"
    if (Wait-Health "http://127.0.0.1:$SrsPort/readyz") {
        Write-Host "srs-service 就绪  http://127.0.0.1:$SrsPort" -ForegroundColor Green
    } else {
        Write-Host "srs-service 未就绪（看日志：/readyz 是否 503、库连不连得上）" -ForegroundColor Red
    }
}

if (-not $SkipTrain) {
    if (Test-Port ([int]$TrainPort)) {
        Write-Host "train-service 已在 :$TrainPort 监听，跳过启动" -ForegroundColor Yellow
    } else {
        $env:TRAIN_DATABASE_URL = $TrainDsn
        $env:PYTHONPATH = "$site;$root\services\train-service"
        Start-Process -FilePath $python -WindowStyle Hidden -WorkingDirectory "$root\services\train-service" `
            -ArgumentList "-m", "uvicorn", "app.main:app", "--port", "$TrainPort"
        if (Wait-Health "http://127.0.0.1:$TrainPort/healthz") {
            Write-Host "train-service 就绪 http://127.0.0.1:$TrainPort" -ForegroundColor Green
        } else {
            Write-Host "train-service 未就绪（无库也能起，检查端口占用）" -ForegroundColor Red
        }
    }
}

Write-Host ""
Write-Host "冒烟（会新建一个干净用户）：" -ForegroundColor Cyan
Write-Host "  $python scripts\smoke_srs.py --base http://127.0.0.1:$SrsPort"
Write-Host ""
Write-Host "手动三步：" -ForegroundColor Cyan
Write-Host "  curl -X POST http://127.0.0.1:$SrsPort/srs/books/1/join -H `"X-User-Id: 7`""
Write-Host "  curl -X POST http://127.0.0.1:$SrsPort/srs/draw          -H `"X-User-Id: 7`" -d '{}' -H `"Content-Type: application/json`""
Write-Host "  curl        http://127.0.0.1:$SrsPort/srs/today         -H `"X-User-Id: 7`""