package bench

// phpDriver times a PHP unit over its recorded cases. The manifest is the sixth argument: cases name the
// export (`createComment`) and the manifest's receiver says where it lives (`XML_Util`). The first version
// went through function_exists only, so static-class methods timed nothing and bench said "not implemented".
const phpDriver = `<?php
// php bench.php <unit.php> <cases.jsonl> <out.json> <min_ms> <repeat> <manifest.json>
[$script, $unit, $cases_path, $out_path, $min_ms, $repeat, $manifest_path] = $argv + [null, null, null, false, 100, 1, ''];
$min_ms = (float) $min_ms;
$repeat = (int) $repeat;
require $unit;

$paths = [];
if (!empty($manifest_path) && is_file($manifest_path)) {
    $manifest = json_decode(file_get_contents($manifest_path), true);
    foreach (($manifest['exports'] ?? []) as $e) {
        $receiver = $e['receiver'] ?? '';
        $paths[$e['name']] = $receiver === '' ? $e['name'] : $receiver . '::' . $e['name'];
    }
}

$byFn = [];
foreach (file($cases_path, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES) as $line) {
    $c = json_decode($line, true);
    $byFn[$c['fn']][] = $c['args'] ?? [];
}

$rows = [];
foreach ($byFn as $name => $argsets) {
    $fqn = $paths[$name] ?? $name;
    if (!is_callable($fqn)) { continue; }
    foreach ($argsets as $args) {
        try { $fqn(...$args); } catch (Throwable $e) {}
    }
    $rounds = 0;
    $start = hrtime(true);
    do {
        for ($r = 0; $r < $repeat; $r++) {
            foreach ($argsets as $args) {
                try { $fqn(...$args); } catch (Throwable $e) {}
            }
        }
        $rounds++;
        $elapsed = hrtime(true) - $start;
    } while ($elapsed / 1e6 < $min_ms && $rounds < 10000);
    $rows[] = ['name' => $name, 'cases' => count($argsets),
        'ns' => $elapsed / ($rounds * $repeat * count($argsets))];
}
file_put_contents($out_path, json_encode($rows));
`
