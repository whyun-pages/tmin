$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    go test ./... -timeout 90s
    if ($LASTEXITCODE -ne 0) { throw '测试失败，未执行构建。' }
    go build -tags production -trimpath -ldflags '-s -w -H windowsgui' -o bin/tmin.exe .
    if ($LASTEXITCODE -ne 0) { throw '构建失败。' }
    Write-Host '已生成 bin/tmin.exe'
} finally {
    Pop-Location
}
