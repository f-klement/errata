<?php
// The NEON oracle: it decodes each file it is given as nette/neon 3.4.10
// decodes it (Neon::decodeFile, which drops a BOM as nette/di's NeonAdapter
// does), and prints one line of JSON for each: every leaf of the value,
// in order, as [its path as JSON, its kind, its text], or Nette's refusal.
// A path holds an array's keys as PHP keeps them, an integer or a string.
// The kinds are null, bool, int, float, string, date, entity and empty, an
// empty array.
//
//   composer install && php oracle.php FILE...
//
// composer.json pins nette/neon; the oracle refuses to run with another.
// CI never runs it: the corpus it writes is committed (neon_oracle_test.go).
require __DIR__ . '/vendor/autoload.php';

const PIN = '3.4.10';
$have = ltrim(\Composer\InstalledVersions::getPrettyVersion('nette/neon'), 'v');
if ($have !== PIN) {
    fwrite(STDERR, "nette/neon is $have, the corpus pins " . PIN . "\n");
    exit(1);
}
ini_set('display_errors', 'stderr');

const FLAGS = JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_INVALID_UTF8_SUBSTITUTE;

function leaves(mixed $v, array $path, array &$out): void
{
    if (is_array($v) && $v !== []) {
        foreach ($v as $k => $x) {
            leaves($x, [...$path, $k], $out);
        }
        return;
    }
    [$kind, $text] = match (true) {
        $v === [] => ['empty', ''],
        $v === null => ['null', ''],
        is_bool($v) => ['bool', $v ? 'true' : 'false'],
        is_int($v) => ['int', (string) $v],
        is_float($v) => ['float', var_export($v, true)],
        is_string($v) => ['string', $v],
        $v instanceof \DateTimeInterface => ['date', $v->format(DATE_ATOM)],
        $v instanceof \Nette\Neon\Entity => ['entity', ''],
    };
    $out[] = [json_encode($path, FLAGS), $kind, $text];
}

foreach (array_slice($argv, 1) as $file) {
    try {
        $value = \Nette\Neon\Neon::decodeFile($file);
    } catch (\Nette\Neon\Exception $e) {
        echo json_encode(['refused' => $e->getMessage()], FLAGS), "\n";
        continue;
    }
    $out = [];
    leaves($value, [], $out);
    echo json_encode(['entries' => $out], FLAGS), "\n";
}
