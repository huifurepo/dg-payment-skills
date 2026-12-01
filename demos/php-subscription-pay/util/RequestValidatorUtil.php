<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
final class RequestValidatorUtil
{
    public static function validate(string $slug, string $direction, \stdClass $data): void
    {
        if ($direction!=='request') { return; } // Only outbound request fields are schema-validated.
        $fields = array_values(array_filter(ContractUtil::get($slug)['fields'], static fn($f) => $f['direction'] === $direction));
        if (!$fields) { throw new \InvalidArgumentException('Unknown contract direction'); }
        $allowed = [];
        foreach ($fields as $field) {
            $path = $field['path'];
            if (str_contains($path, '[].')) {
                [$parent, $child] = explode('[].', $path, 2);
                if (isset($data->{$parent}) && is_array($data->{$parent})) {
                    foreach ($data->{$parent} as $item) {
                        if (!$item instanceof \stdClass) { throw new \InvalidArgumentException("$parent requires object elements"); }
                        self::field($field, $item, $child, true);
                    }
                }
            } else {
                $allowed[] = $path;
                self::field($field, $data, $path, true);
            }
        }
        foreach (get_object_vars($data) as $name => $_) {
            if (!in_array($name, $allowed, true)) { throw new \InvalidArgumentException("Unknown request field: $name"); }
        }
        $enums = ['bind_card_method'=>['1','2'], 'deduction_first_force'=>['Y'], 'dc_type'=>['C','D','S'],
            'sms_notification_type'=>['1','2']];
        foreach ($enums as $key=>$values) {
            if (isset($data->{$key}) && !in_array($data->{$key}, $values, true)) { throw new \InvalidArgumentException("Unsupported $key"); }
        }
        if (($data->bind_card_method ?? null) === '1' && empty($data->card_no_rsa)) { throw new \InvalidArgumentException('Card number required for method 1'); }
        if (isset($data->bill_nos)) {
            $parts=explode(';', $data->bill_nos);
            if (preg_match_all('/./us',$data->bill_nos)>2000 || in_array('', $parts, true) || count($parts)!==count(array_unique($parts))) { throw new \InvalidArgumentException('Invalid bill_nos'); }
        }
        if ($slug === 'sms-send-record' && $data->status !== 'S') { throw new \InvalidArgumentException('Only successful SMS receipts may be reported'); }
        foreach (['page_ret_url','custom_notify_url'] as $key) {
            if (isset($data->{$key}) && (!filter_var($data->{$key}, FILTER_VALIDATE_URL) || !in_array(parse_url($data->{$key}, PHP_URL_SCHEME), ['https','http'], true))) { throw new \InvalidArgumentException("Invalid $key"); }
        }
    }

    private static function field(array $f, \stdClass $data, string $key, bool $required): void
    {
        $present=property_exists($data, $key); $value=$data->{$key} ?? null;
        if ($required && in_array($f['required'], ['必填','Y'], true) && (!$present || $value === null || $value === '')) { throw new \InvalidArgumentException("Missing {$f['path']}"); }
        if (!$present) { return; }
        if (!in_array($f['required'],['必填','Y'],true) && str_contains($f['description'],'为空') && ($value===null || ($value==='' && $f['container']!=='array'))) { return; }
        if ($value === null) { throw new \InvalidArgumentException("Null not documented: {$f['path']}"); }
        if ($f['container'] === 'array') {
            if (!is_array($value) || !array_is_list($value)) { throw new \InvalidArgumentException("Expected array: $key"); }
            return;
        }
        if (!is_string($value)) { throw new \InvalidArgumentException("Expected string: $key"); }
        $length=preg_match_all('/./us', $value);
        if ($length === false || ($f['length'] !== null && ($length>$f['length'] || ($f['fixed'] && $length!==$f['length'])))) { throw new \InvalidArgumentException("Length invalid: $key"); }
        if (str_contains($f['description'], 'yyyyMMdd') || in_array($key,['req_date','org_req_date','send_time'],true)) {
            $format = ($f['length'] === 14 || $key === 'send_time') ? 'YmdHis' : 'Ymd';
            $date=\DateTimeImmutable::createFromFormat('!'.$format, $value, new \DateTimeZone('UTC'));
            if (!$date || $date->format($format)!==$value) { throw new \InvalidArgumentException("Invalid calendar value: $key"); }
        }
        if (str_contains($f['description'], '保留2位小数') || ($f['raw_type'] === '大于0，保留2位小数')) {
            if (!preg_match('/^(?:0|[1-9][0-9]*)\.[0-9]{2}$/D', $value) || (str_contains($f['description'].$f['raw_type'], '大于0') && $value === '0.00')) { throw new \InvalidArgumentException("Invalid decimal amount: $key"); }
        }
    }
}
