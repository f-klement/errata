# Asks PowerShell what each case gen.go wrote under $args[0] holds, and
# prints one JSON line a case: its name and what Import-PowerShellDataFile
# returned, each value with its type and its text as [string] writes it,
# or its error; for a manifest case, what Test-ModuleManifest read, with
# the stub modules under mods on the module path. $args[1] names the
# culture to read under, none for the image's own. gen.go's header says
# how to run it.
$ErrorActionPreference = 'Stop'
$dir = $args[0]
if ($args[1] -and $args[1] -ne 'none') { [System.Globalization.CultureInfo]::CurrentCulture = [System.Globalization.CultureInfo]::new($args[1]) }
$env:PSModulePath = Join-Path $dir 'mods'

function Ser($v) {
  if ($null -eq $v) { return [ordered]@{t = 'null' } }
  if ($v -is [System.Collections.IDictionary]) {
    $pairs = [System.Collections.Generic.List[object]]::new()
    foreach ($k in $v.Keys) { $pairs.Add([ordered]@{k = (Ser $k); v = (Ser $v[$k]) }) }
    return [ordered]@{t = 'table'; m = $pairs }
  }
  if ($v -is [array]) {
    $items = [System.Collections.Generic.List[object]]::new()
    foreach ($i in $v) { $items.Add((Ser $i)) }
    return [ordered]@{t = 'array'; a = $items }
  }
  return [ordered]@{t = $v.GetType().Name; s = [string]$v }
}

"PS " + $PSVersionTable.PSVersion.ToString() + " culture " + [System.Globalization.CultureInfo]::CurrentCulture.Name
foreach ($f in Get-ChildItem -LiteralPath (Join-Path $dir 'data') -Filter *.psd1 | Sort-Object Name) {
  $r = [ordered]@{case = $f.BaseName }
  try { $r.data = Ser (Import-PowerShellDataFile -LiteralPath $f.FullName) } catch { $r.err = $_.Exception.Message }
  $m = Join-Path (Join-Path $dir 'man') $f.Name
  if (Test-Path -LiteralPath $m) {
    $t = [ordered]@{}
    try {
      $mi = Test-ModuleManifest -Path $m -ErrorAction Stop -WarningAction SilentlyContinue
      $t.version = [string]$mi.Version
      $t.psversion = [string]$mi.PowerShellVersion
      $t.req = @($mi.RequiredModules | ForEach-Object { [ordered]@{n = $_.Name; v = [string]$_.Version } })
      $t.tags = @($mi.Tags)
      $t.pre = [string]$mi.PrivateData.PSData.Prerelease
    } catch { $t.err = $_.Exception.Message }
    $r.tmm = $t
  }
  $r | ConvertTo-Json -Depth 100 -Compress
}
