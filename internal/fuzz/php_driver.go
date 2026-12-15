package fuzz

// phpOriginal answers a calls file on the original PHP unit, the way rubyOriginal does for Ruby. A static
// method is reached as XML_Util.createComment in the case path, so a dot splits class and method.
const phpOriginal = `<?php
[$script, $unit, $calls_path, $out_path] = $argv;
require $unit;

function decode($v) {
    if (is_array($v)) {
        if (array_key_exists('$number', $v)) {
            $n = $v['$number'];
            if ($n === 'NaN') return NAN;
            if ($n === 'Infinity') return INF;
            if ($n === '-Infinity') return -INF;
            if ($n === '-0') return -0.0;
        }
        if (array_key_exists('$bigint', $v)) return intval($v['$bigint']);
        if (array_key_exists('$undefined', $v)) return null;
        return array_map('decode', $v);
    }
    return $v;
}

function mark($v) {
    if (is_float($v)) {
        if (is_nan($v)) return ['$number' => 'NaN'];
        if (is_infinite($v)) return ['$number' => $v > 0 ? 'Infinity' : '-Infinity'];
        if ($v == 0 && fdiv(1, $v) < 0) return ['$number' => '-0'];
        return $v;
    }
    if (is_array($v)) return array_map('mark', $v);
    return $v;
}

function resolve($path) {
    $parts = explode('.', $path);
    $fn = array_pop($parts);
    if (!$parts) {
        return function_exists($fn) ? $fn : null;
    }
    $target = implode('\\', $parts);
    if (!class_exists($target)) return null;
    $cb = [$target, $fn];
    return is_callable($cb) ? $cb : null;
}

$lines = file($calls_path, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES);
$out = fopen($out_path, 'w');
foreach ($lines as $line) {
    $c = json_decode($line, true);
    $name = $c['fn'];
    $path = $c['path'] ?? $name;
    $rawArgs = $c['args'] ?? [];
    $args = decode($rawArgs);
    $answer = ['fn' => $name, 'args' => $rawArgs];
    $cb = resolve($path);
    if ($cb === null) {
        $answer['error'] = 'Error: no such callable';
    } else {
        try {
            $answer['ok'] = mark($cb(...$args));
        } catch (Throwable $e) {
            $answer['error'] = (new ReflectionClass($e))->getShortName() . ': ' . $e->getMessage();
        }
    }
    fwrite($out, json_encode($answer) . "\n");
}
fclose($out);
`
