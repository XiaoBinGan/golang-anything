package fuzz

// powershellOriginal answers a calls file on the original PowerShell unit: it dot-sources the script, decodes
// the wire markers, splats each call's arguments and prints the recorder's JSON lines.
const powershellOriginal = `param(
  [string]$Unit,
  [string]$CallsPath,
  [string]$OutPath
)
$ErrorActionPreference = 'Stop'
. $Unit

function Wire($value) {
  if ($null -eq $value) { return 'null' }
  if ($value -is [string]) { return (ConvertTo-Json $value -Compress) }
  if ($value -is [bool]) { return $(if ($value) { 'true' } else { 'false' }) }
  if ($value -is [double] -or $value -is [int] -or $value -is [long]) {
    if ($value -is [double] -and [double]::IsNaN($value)) { return '{"$number":"NaN"}' }
    if ($value -is [double] -and [double]::IsPositiveInfinity($value)) { return '{"$number":"Infinity"}' }
    if ($value -is [double] -and [double]::IsNegativeInfinity($value)) { return '{"$number":"-Infinity"}' }
    return $value.ToString('R', [System.Globalization.CultureInfo]::InvariantCulture)
  }
  if ($value -is [System.Collections.IEnumerable]) {
    $parts = @()
    foreach ($item in $value) { $parts += (Wire $item) }
    return '[' + ($parts -join ',') + ']'
  }
  return (ConvertTo-Json ([string]$value) -Compress)
}

function Decode($v) {
  if ($null -eq $v) { return $null }
  if ($v -is [System.Management.Automation.PSCustomObject]) {
    $props = $v.PSObject.Properties
    if ($props['$number']) {
      $n = $v.'$number'
      if ($n -eq 'NaN') { return [double]::NaN }
      if ($n -eq 'Infinity') { return [double]::PositiveInfinity }
      if ($n -eq '-Infinity') { return [double]::NegativeInfinity }
      if ($n -eq '-0') { return [double]::Parse('-0', [System.Globalization.CultureInfo]::InvariantCulture) }
    }
    if ($props['$bigint']) { return [long]$v.'$bigint' }
    if ($props['$undefined']) { return $null }
  }
  return $v
}

$lines = New-Object System.Collections.Generic.List[string]
foreach ($line in Get-Content $CallsPath) {
  if ($line.Trim() -eq '') { continue }
  $c = $line | ConvertFrom-Json
  $name = $c.fn
  $rawArgs = @()
  if ($null -ne $c.args) { $rawArgs = @($c.args) }
  $decoded = @()
  $wires = @()
  foreach ($a in $rawArgs) {
    $d = Decode $a
    $decoded += ,$d
    $wires += (Wire $d)
  }
  $argsJson = '[' + ($wires -join ',') + ']'
  try {
    $answer = & $name @decoded
    $lines.Add('{"fn":"' + $name + '","args":' + $argsJson + ',"ok":' + (Wire $answer) + '}')
  } catch {
    $kind = $_.Exception.GetType().Name
    $msg = $_.Exception.Message.Replace('\', '\\').Replace('"', '\"').Replace([string][char]10, '\n')
    $lines.Add('{"fn":"' + $name + '","args":' + $argsJson + ',"error":"' + $kind + ': ' + $msg + '"}')
  }
}
Set-Content -Path $OutPath -Value $lines -Encoding utf8
`
