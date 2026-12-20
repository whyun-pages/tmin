<#
.SYNOPSIS
  编译替明并打包为 MSIX，用于提交微软商店或本机安装测试。GitHub Actions 推送 tag 时也调用本脚本。

.EXAMPLE
  .\packaging\msix\pack.ps1                      # 使用 package.psd1 中的商店标识打包（提交商店用，无需签名）
  .\packaging\msix\pack.ps1 -Version 1.0.1.0     # 指定版本号
  .\packaging\msix\pack.ps1 -SelfSign            # 使用自签名证书和测试标识打包，便于在本机安装测试
#>
param(
    [string]$Version,
    [switch]$SelfSign,
    [switch]$SkipBuild,
    [string]$OutDir
)
$ErrorActionPreference = 'Stop'
$msixDir = $PSScriptRoot
$root = Split-Path (Split-Path $msixDir -Parent) -Parent
$out = if ($OutDir) { $OutDir } else { Join-Path $root 'dist' }
$layout = Join-Path $out 'msix-layout'

$config = Import-PowerShellDataFile (Join-Path $msixDir 'package.psd1')
if ($Version) { $config.Version = $Version }
if ($config.Version -notmatch '^\d+\.\d+\.\d+\.0$') { throw "版本号 $($config.Version) 无效：需为 x.y.z.0 格式，商店要求第四段为 0。" }
if ($SelfSign) {
    # 本机测试使用固定的测试标识，生成的包不能用于商店提交。
    $config.IdentityName = 'Tmin.LocalTest'
    $config.Publisher = 'CN=TminLocalTest'
    $config.PublisherDisplayName = 'Tmin Local Test'
}

$sdk = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\*\x64\makeappx.exe' -ErrorAction SilentlyContinue |
    Sort-Object { [version]$_.Directory.Parent.Name } -Descending | Select-Object -First 1
if (-not $sdk) { throw '未找到 makeappx.exe，请安装 Windows 10/11 SDK。' }
$bin = $sdk.DirectoryName

if (Test-Path $layout) { Remove-Item -Recurse -Force $layout }
New-Item -ItemType Directory -Force $layout | Out-Null

if (-not $SkipBuild) {
    Push-Location $root
    try {
        go build -trimpath -ldflags '-s -w -H windowsgui' -o (Join-Path $layout 'tmin.exe') .
        if ($LASTEXITCODE -ne 0) { throw '编译失败。' }
    } finally { Pop-Location }
} else {
    Copy-Item (Join-Path $root 'bin\tmin.exe') $layout
}

Copy-Item -Recurse (Join-Path $msixDir 'Images') (Join-Path $layout 'Images')

$escape = { param($value) [Security.SecurityElement]::Escape([string]$value) }
$manifest = Get-Content (Join-Path $msixDir 'AppxManifest.xml') -Raw -Encoding UTF8
foreach ($key in 'IdentityName', 'Publisher', 'PublisherDisplayName', 'DisplayName', 'Version') {
    $manifest = $manifest.Replace("{{$key}}", (& $escape $config[$key]))
}
[IO.File]::WriteAllText((Join-Path $layout 'AppxManifest.xml'), $manifest, (New-Object Text.UTF8Encoding $false))

# resources.pri 让系统按缩放比例选择 Images 下带 scale/targetsize 限定符的图标。
$priConfig = Join-Path $out 'priconfig.xml'
& (Join-Path $bin 'makepri.exe') createconfig /cf $priConfig /dq zh-CN /pv 10.0.0 /o | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'makepri createconfig 失败。' }
# 单个 MSIX（非 bundle）需要把所有缩放比例放进同一个 resources.pri，去掉按缩放拆分的配置。
[xml]$pri = Get-Content $priConfig -Raw
$pri.resources.SelectNodes('packaging') | ForEach-Object { [void]$pri.resources.RemoveChild($_) }
$pri.Save($priConfig)
& (Join-Path $bin 'makepri.exe') new /pr $layout /cf $priConfig /mn (Join-Path $layout 'AppxManifest.xml') /of (Join-Path $layout 'resources.pri') /o | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'makepri new 失败。' }

$suffix = if ($SelfSign) { '_localtest' } else { '' }
$package = Join-Path $out "tmin_$($config.Version)_x64$suffix.msix"
& (Join-Path $bin 'makeappx.exe') pack /d $layout /p $package /o | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'makeappx pack 失败。' }

if ($SelfSign) {
    $cert = Get-ChildItem Cert:\CurrentUser\My | Where-Object { $_.Subject -eq $config.Publisher -and $_.NotAfter -gt (Get-Date) } | Select-Object -First 1
    if (-not $cert) {
        $cert = New-SelfSignedCertificate -Type Custom -Subject $config.Publisher -KeyUsage DigitalSignature -FriendlyName 'Tmin local test' `
            -CertStoreLocation Cert:\CurrentUser\My -TextExtension @('2.5.29.37={text}1.3.6.1.5.5.7.3.3', '2.5.29.19={text}')
    }
    & (Join-Path $bin 'signtool.exe') sign /fd SHA256 /sha1 $cert.Thumbprint $package
    if ($LASTEXITCODE -ne 0) { throw '签名失败。' }
    $cer = Join-Path $out 'tmin-localtest.cer'
    Export-Certificate -Cert $cert -FilePath $cer | Out-Null
    Write-Host "已签名：$package"
    Write-Host "本机安装前，以管理员身份把 $cer 导入“本地计算机\受信任的人”："
    Write-Host "  Import-Certificate -FilePath '$cer' -CertStoreLocation Cert:\LocalMachine\TrustedPeople"
    Write-Host "  Add-AppxPackage '$package'"
} else {
    Write-Host "已生成：$package"
    Write-Host '提交商店时直接上传该文件，商店会重新签名。'
}
