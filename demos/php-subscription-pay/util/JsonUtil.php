<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

/** Fastjson-compatible subset; response-only decimals use exact tokens, never floats. */
final class JsonUtil
{
    public static function encode(mixed $value): string
    {
        if ($value instanceof DecimalNumberUtil) { return $value->canonical(); }
        if ($value instanceof \stdClass) {
            $fields = get_object_vars($value);
            uksort($fields, static fn($a, $b) => strcmp(iconv('UTF-8', 'UTF-16BE', (string)$a), iconv('UTF-8', 'UTF-16BE', (string)$b)));
            $pairs = [];
            foreach ($fields as $key => $item) {
                if ($item !== null) { $pairs[] = self::encode((string)$key) . ':' . self::encode($item); }
            }
            return '{' . implode(',', $pairs) . '}';
        }
        if (is_array($value)) {
            if (!array_is_list($value)) { throw new \InvalidArgumentException('Use stdClass for JSON objects'); }
            return '[' . implode(',', array_map(self::encode(...), $value)) . ']';
        }
        if (is_float($value) || is_object($value) || is_resource($value)) {
            throw new \InvalidArgumentException('Unsupported JSON numeric/object representation');
        }
        $encoded=json_encode($value, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
        if (!is_string($value)) { return $encoded; }
        // Match complete escape tokens so a literal "\\u000b" stays literal.
        return preg_replace_callback('/\\\\(?:u[0-9a-fA-F]{4}|.)|[\x{007F}-\x{009F}]/us', static function(array $m): string {
            $token=$m[0];
            if (str_starts_with($token,'\\u')) { return '\\u'.strtoupper(substr($token,2)); }
            if ($token[0]==='\\') { return $token; }
            $code=unpack('N',iconv('UTF-8','UTF-32BE',$token))[1];
            return sprintf('\\u%04X',$code);
        }, $encoded);
    }

    /** Parse without losing number spelling/precision or accepting duplicate object keys. */
    public static function decode(string $json): mixed
    {
        return self::parse($json, false);
    }

    /** Only synchronous responses may contain exact decimal tokens. */
    public static function decodeResponse(string $json): mixed
    {
        return self::parse($json, true);
    }

    private static function parse(string $json, bool $response): mixed
    {
        $at = 0;
        $read = function (int $depth = 0) use (&$read, &$at, $json, $response): mixed {
            if ($depth > 64) { throw new \UnexpectedValueException('JSON nesting limit'); }
            while (isset($json[$at]) && str_contains(" \r\n\t", $json[$at])) { $at++; }
            $ch = $json[$at] ?? '';
            if ($ch === '"') {
                $start = $at++;
                while (isset($json[$at])) {
                    if ($json[$at] === '\\') { $at += 2; continue; }
                    if ($json[$at++] === '"') { return json_decode(substr($json, $start, $at-$start), false, 64, JSON_THROW_ON_ERROR); }
                }
                throw new \UnexpectedValueException('Unterminated JSON string');
            }
            if ($ch === '{' || $ch === '[') {
                $object = $ch === '{'; $end = $object ? '}' : ']'; $at++;
                $result = $object ? new \stdClass() : [];
                while (isset($json[$at]) && str_contains(" \r\n\t", $json[$at])) { $at++; }
                if (($json[$at] ?? '') === $end) { $at++; return $result; }
                do {
                    if ($object) {
                        $key = $read($depth+1);
                        if (!is_string($key) || property_exists($result, $key)) { throw new \UnexpectedValueException('Invalid/duplicate JSON key'); }
                        while (isset($json[$at]) && str_contains(" \r\n\t", $json[$at])) { $at++; }
                        if (($json[$at++] ?? '') !== ':') { throw new \UnexpectedValueException('Missing colon'); }
                        $result->{$key} = $read($depth+1);
                    } else { $result[] = $read($depth+1); }
                    while (isset($json[$at]) && str_contains(" \r\n\t", $json[$at])) { $at++; }
                    $sep = $json[$at++] ?? '';
                    if ($sep === $end) { return $result; }
                    if ($sep !== ',') { throw new \UnexpectedValueException('Invalid JSON separator'); }
                } while (true);
            }
            foreach (['true'=>true, 'false'=>false, 'null'=>null] as $token=>$value) {
                if (substr($json, $at, strlen($token)) === $token) { $at += strlen($token); return $value; }
            }
            if (preg_match('/\G-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/', $json, $m, 0, $at)) {
                $at += strlen($m[0]);
                if ($response && str_contains($m[0], '.') && strpbrk($m[0], 'eE')===false) { return new DecimalNumberUtil($m[0]); }
                if (strpbrk($m[0], '.eE') !== false || $m[0] === '-0' || filter_var($m[0], FILTER_VALIDATE_INT) === false) {
                    throw new \UnexpectedValueException('Unsupported numeric lexeme: require exact integer or documented String');
                }
                return (int)$m[0];
            }
            throw new \UnexpectedValueException('Invalid JSON value');
        };
        $value = $read();
        if (trim(substr($json, $at), " \r\n\t") !== '') { throw new \UnexpectedValueException('Trailing JSON content'); }
        return $value;
    }
}
