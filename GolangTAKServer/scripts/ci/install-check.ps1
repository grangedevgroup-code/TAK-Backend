# Installs the published release the way the README says, then the program named in PROGRAM over it, and uses both in the same window.
$ErrorActionPreference = 'Stop'
$installer = Get-Content -Raw scripts\install.ps1

function Assert-Success([string]$What) {
    if ($LASTEXITCODE -ne 0) { throw "$What failed with code $LASTEXITCODE" }
}

if ((Get-ExecutionPolicy) -ne 'Restricted') { throw 'this check has to run with the script policy of a new Windows' }

$installer | Invoke-Expression
Assert-Success 'installing the published release'
golangtakserver version
Assert-Success 'the new command in the window of the install'
golangtakserver selftest
Assert-Success 'the test of the published release'

$env:GOLANGTAKSERVER_BINARY = "$PWD\dist\$env:PROGRAM"
$installer | Invoke-Expression
Assert-Success 'installing this build'
$version = golangtakserver version
Write-Host $version
if ($version -notmatch 'GolangTAKServer ci ') { throw 'the old program is still there' }
golangtakserver selftest
Assert-Success 'the test of this build'
golangtakserver user add alice --groups Blue
Assert-Success 'adding a user'
golangtakserver uninstall --purge
Assert-Success 'removing the server'
