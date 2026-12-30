package record

// powershellDriver records a PowerShell unit: it dot-sources the script, calls every planned function with
// literal arguments, and writes one JSON line per call. PowerShell has ConvertTo-Json, so the values go in as
// literals and the answers come back through the same marker dialect the other recorders use.
const powershellDriver = `# The recorder for PowerShell units.
#
#   pwsh -NoLogo -File record.ps1 <unit.ps1> <out.jsonl> <plan.json> [extra.jsonl] [only]
param(
  [string]$Unit,
  [string]$OutPath,
  [string]$PlanPath,
  [string]$ExtraPath = '',
  [string]$Only = '',
  [string]$CovPath = ''
)

$ErrorActionPreference = 'Stop'
# A .psm1 is a module, not a script: dot-sourcing it does not define its functions for the driver.
if ([System.IO.Path]::GetExtension($Unit) -ieq '.psm1') {
  Import-Module -Name $Unit -Force -Global -DisableNameChecking -ErrorAction Stop
} else {
  . $Unit
}

$global:__gaHitLines = New-Object System.Collections.Generic.List[int]
if ($CovPath) {
  $unitLines = @(Get-Content $Unit)
  for ($i = 0; $i -lt $unitLines.Count; $i++) {
    $t = $unitLines[$i].Trim()
    if ($t -eq '' -or $t -eq '}' -or $t -eq '{' -or $t.StartsWith('#') -or $t -match '^function\b' -or $t -match '^param\b') { continue }
    $lineNo = $i + 1
    Set-PSBreakpoint -Script (Resolve-Path $Unit).Path -Line $lineNo -Action { [void]$global:__gaHitLines.Add($lineNo) }.GetNewClosure() | Out-Null
  }
}

$plan = Get-Content $PlanPath -Raw | ConvertFrom-Json
$onlyList = @($Only -split ',' | Where-Object { $_ -ne '' })
$namesByFn = @{}
foreach ($entry in $plan.PSObject.Properties) { $namesByFn[$entry.Name] = @($entry.Value.names) }

function ValuesFor([string]$type) {
  $strings = @('', 'a', 'abc', '  ', 'a b  c', "it's", 'a/b', '~0~1', '中文 字', 'a\b', 'a|b', 'a;b', '--flag', '0')
  switch ($type) {
    'int'     { return @(0, 1, -1, 2, 7, -13, 100) }
    'float'   { return @(0.0, 1.0, -1.0, 2.0, 0.5, -0.5) }
    'boolean' { return @($true, $false) }
    'String'  { return $strings }
    'char'    { return @('a', 'Z', '0') }
    default   { return @($strings[0..7] + @(0, 1, -1, $true, $false)) }
  }
}

function Literal($value, [string]$type) {
  if ($null -eq $value) { return '$null' }
  if ($value -is [string]) { return "'" + $value.Replace("'", "''") + "'" }
  if ($value -is [bool]) { return $(if ($value) { '$true' } else { '$false' }) }
  if ($value -is [double]) {
    if ([double]::IsNaN($value)) { return '[double]::NaN' }
    if ([double]::IsPositiveInfinity($value)) { return '[double]::PositiveInfinity' }
    if ([double]::IsNegativeInfinity($value)) { return '[double]::NegativeInfinity' }
    return $value.ToString('R', [System.Globalization.CultureInfo]::InvariantCulture)
  }
  return $value.ToString()
}

function Wire($value) {
  if ($null -eq $value) { return 'null' }
  if ($value -is [string]) { return (ConvertTo-Json $value -Compress) }
  if ($value -is [bool]) { return $(if ($value) { 'true' } else { 'false' }) }
  if ($value -is [double] -or $value -is [single]) {
    if ([double]::IsNaN([double]$value)) { return '{"$number":"NaN"}' }
    if ([double]::IsPositiveInfinity([double]$value)) { return '{"$number":"Infinity"}' }
    if ([double]::IsNegativeInfinity([double]$value)) { return '{"$number":"-Infinity"}' }
    return ([double]$value).ToString('R', [System.Globalization.CultureInfo]::InvariantCulture)
  }
  if ($value -is [decimal]) {
    return $value.ToString('G', [System.Globalization.CultureInfo]::InvariantCulture)
  }
  if ($value -is [byte] -or $value -is [sbyte] -or $value -is [int16] -or $value -is [uint16] -or
      $value -is [int] -or $value -is [uint32] -or $value -is [long] -or $value -is [uint64]) {
    return $value.ToString([System.Globalization.CultureInfo]::InvariantCulture)
  }
  # Ordered dictionaries, hashtables and PSCustomObjects are JSON objects. Enumerating them made
  # Get-WordCount record an array of DictionaryEntry strings instead of the object its callers see.
  if ($value -is [System.Collections.IDictionary]) {
    $parts = @()
    foreach ($key in $value.Keys) {
      $parts += ((ConvertTo-Json ([string]$key) -Compress) + ':' + (Wire $value[$key]))
    }
    return '{' + ($parts -join ',') + '}'
  }
  if ($value -is [System.Management.Automation.PSCustomObject]) {
    $parts = @()
    foreach ($prop in $value.PSObject.Properties) {
      $parts += ((ConvertTo-Json ([string]$prop.Name) -Compress) + ':' + (Wire $prop.Value))
    }
    return '{' + ($parts -join ',') + '}'
  }
  if ($value -is [System.Collections.IEnumerable]) {
    $parts = @()
    foreach ($item in $value) { $parts += Wire $item }
    return '[' + ($parts -join ',') + ']'
  }
  return (ConvertTo-Json ([string]$value) -Compress)
}

function Test-Undefined($value) {
  if (-not ($value -is [System.Management.Automation.PSCustomObject])) { return $false }
  $props = @($value.PSObject.Properties)
  return ($props.Count -eq 1 -and $props[0].Name -eq '$undefined' -and $props[0].Value -is [bool] -and $props[0].Value)
}

# Input cases are JSON. PowerShell functions declare [hashtable], [string[]] and typed parameters,
# so hand them values shaped the way PowerShell callers pass them, not PSCustomObjects.
function PowerArg($value) {
  if ($null -eq $value) { return $null }
  if ($value -is [System.Management.Automation.PSCustomObject]) {
    $table = @{}
    foreach ($prop in $value.PSObject.Properties) { $table[$prop.Name] = PowerArg $prop.Value }
    return $table
  }
  if ($value -is [System.Collections.IList] -and -not ($value -is [string])) {
    $items = @()
    foreach ($item in $value) { $items += ,(PowerArg $item) }
    return ,$items
  }
  return $value
}

# record writes resume flags between attempts: cases before from are replayed
# without being recorded, and omit names inputs left out after a timeout.
$flags = @{ from = 0; omit = @() }
if ($env:GOLANG_ANYTHING_RECORD_FLAGS) {
  try { $flags = Get-Content $env:GOLANG_ANYTHING_RECORD_FLAGS -Raw | ConvertFrom-Json } catch {}
}
$fromIndex = 0
if ($null -ne $flags.from) { $fromIndex = [int]$flags.from }
$omit = @{}
foreach ($i in @($flags.omit)) { if ($null -ne $i) { $omit[[int]$i] = $true } }
$progressPath = $env:GOLANG_ANYTHING_PROGRESS
if (-not $progressPath) { $progressPath = $env:RUST_ANYTHING_PROGRESS }
$progress = if ($progressPath) { [System.IO.StreamWriter]::new($progressPath, $true) } else { $null }
$out = [System.IO.StreamWriter]::new($OutPath, $false)
$script:caseIndex = 0
$script:written = 0
function Begin-Case {
  $index = $script:caseIndex
  $script:caseIndex++
  if ($omit.ContainsKey($index)) { return -1 }
  if ($progress) {
    $progress.WriteLine($index)
    $progress.Flush()
  }
  return $index
}
function Write-Case([int]$index, [string]$line) {
  if ($index -lt 0 -or $index -lt $fromIndex) { return }
  $out.WriteLine($line)
  $out.Flush()
  $script:written++
}
function Write-Failure([int]$index, $failure, [string]$argsJson) {
  $ex = $failure.Exception
  # A command the recording did not load is a gap in the harness, not the unit's behavior. A
  # CommandNotFoundException the unit throws itself has no ObjectNotFound target and still records.
  if ($ex -is [System.Management.Automation.CommandNotFoundException] -and
      $failure.CategoryInfo.Category -eq [System.Management.Automation.ErrorCategory]::ObjectNotFound -and
      $failure.CategoryInfo.TargetName) {
    $target = [string]$failure.CategoryInfo.TargetName
    $out.Close()
    if ($progress) { $progress.Close() }
    $tick = [string][char]96
    [Console]::Error.WriteLine('golang-anything: the unit called ' + $tick + $target + $tick + ', which the recording did not load')
    exit 1
  }
  $kind = $ex.GetType().FullName
  $message = ConvertTo-Json ($kind + ': ' + $ex.Message) -Compress
  Write-Case $index ('{"fn":"' + $script:CallName + '","args":' + $argsJson + ',"error":' + $message + '}')
}
foreach ($entry in $plan.PSObject.Properties) {
  $name = $entry.Name
  if ($onlyList.Count -gt 0 -and $onlyList -notcontains $name) { continue }
  $types = @($entry.Value.types)
  $tables = @()
  foreach ($t in $types) { $tables += ,(ValuesFor $t) }
  if ($tables.Count -eq 0) { $tables = @() }

  $calls = @()
  if ($tables.Count -eq 0) {
    $calls += ,@()
  } else {
    $longest = ($tables | ForEach-Object { $_.Count } | Measure-Object -Maximum).Maximum
    for ($i = 0; $i -lt $longest; $i++) {
      $args = @()
      for ($j = 0; $j -lt $tables.Count; $j++) {
        $col = $tables[$j]
        # Offset each position, as the JS recorder does: without it two parameters of the same type get
        # the same value on every call, so a function taking (Expected, Actual) is only ever asked about
        # equal pairs and a port that ignores its arguments passes the gate. Found on Pester's
        # Is-CollectionSubsequence, whose 13 recorded cases were all "x, x".
        $args += $col[($i + $j * 7) % $col.Count]
      }
      $calls += ,$args
    }
  }

  $names = @($namesByFn[$name])
  foreach ($call in $calls) {
    $index = Begin-Case
    if ($index -lt 0) { continue }
    $lits = @()
    $wires = @()
    for ($k = 0; $k -lt $call.Count; $k++) {
      $lits += (Literal $call[$k] $types[$k])
      $wires += (Wire $call[$k])
    }
    $argsJson = '[' + ($wires -join ',') + ']'
    # Splatting, not "$name(a, b)": PowerShell separates arguments with spaces, so a comma builds one array
    # argument. Binding by parameter name when the plan carries them keeps a skipped optional value
    # in its own position instead of shifting every argument after it.
    $script:CallName = $name
    try {
      if ($names.Count -gt 0 -and $call.Count -le $names.Count) {
        $splat = @{}
        for ($k = 0; $k -lt $call.Count; $k++) { $splat[[string]$names[$k]] = $call[$k] }
        $answer = & $name @splat
      } else {
        $answer = & $name @call
      }
      Write-Case $index ('{"fn":"' + $name + '","args":' + $argsJson + ',"ok":' + (Wire $answer) + '}')
    } catch {
      Write-Failure $index $_ $argsJson
    }
  }
}
if ($ExtraPath -and (Test-Path $ExtraPath)) {
  foreach ($line in Get-Content $ExtraPath) {
    if ($line.Trim() -eq '') { continue }
    $case = $line | ConvertFrom-Json
    $name = [string]$case.fn
    if ($onlyList.Count -gt 0 -and $onlyList -notcontains $name) { continue }
    $index = Begin-Case
    if ($index -lt 0) { continue }
    $call = @()
    if ($null -ne $case.args) { $call = @($case.args) }
    $wires = @()
    foreach ($a in $call) { $wires += (Wire $a) }
    $argsJson = '[' + ($wires -join ',') + ']'
    $names = @($namesByFn[$name])
    $script:CallName = $name
    try {
      if ($names.Count -gt 0 -and $call.Count -le $names.Count) {
        $splat = @{}
        for ($k = 0; $k -lt $call.Count; $k++) {
          if (Test-Undefined $call[$k]) { continue }
          $splat[[string]$names[$k]] = PowerArg $call[$k]
        }
        $answer = & $name @splat
      } else {
        $positional = @()
        foreach ($a in $call) { $positional += ,(PowerArg $a) }
        $answer = & $name @positional
      }
      Write-Case $index ('{"fn":"' + $name + '","args":' + $argsJson + ',"ok":' + (Wire $answer) + '}')
    } catch {
      Write-Failure $index $_ $argsJson
    }
  }
}
if ($CovPath) {
  Get-PSBreakpoint | Remove-PSBreakpoint
  Set-Content -Path $CovPath -Value ($global:__gaHitLines | Sort-Object -Unique) -Encoding utf8
}
$out.Close()
if ($progress) {
  $progress.WriteLine('end')
  $progress.Close()
}
[Console]::Error.WriteLine("$script:written cases from $Unit")
`
