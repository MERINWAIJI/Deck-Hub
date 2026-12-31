# Builds the installer: powershell -ExecutionPolicy Bypass -File build.ps1
# Needs Go, Rust, the Visual Studio C++ build tools and `cargo install tauri-cli`.
$ErrorActionPreference = 'Stop'
$env:Path = "$env:USERPROFILE\.cargo\bin;$env:Path"
# A short folder: the Windows tools for installers fail on paths over 260 characters.
if (-not $env:CARGO_TARGET_DIR) { $env:CARGO_TARGET_DIR = "$env:TEMP\deck-hub-target" }
Push-Location "$PSScriptRoot\core"
try {
  go vet .; if ($LASTEXITCODE) { throw 'go vet' }
  go build -ldflags '-s -w -H windowsgui' -o ..\build\deck-core.exe .; if ($LASTEXITCODE) { throw 'go build' }
} finally { Pop-Location }
Push-Location "$PSScriptRoot\src-tauri"
try { cargo tauri build; if ($LASTEXITCODE) { throw 'cargo tauri build' } } finally { Pop-Location }
Copy-Item "$env:CARGO_TARGET_DIR\release\bundle\nsis\*-setup.exe" "$PSScriptRoot\build\" -Force
Get-ChildItem "$PSScriptRoot\build" | Select-Object Name, Length
