<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
final class ContractUtil
{
    private static ?array $contracts = null;
    public static function all(): array
    {
        return self::$contracts ??= json_decode(file_get_contents(__DIR__.'/../api_data/api_contract_data.json'), true, 512, JSON_THROW_ON_ERROR)['contracts'];
    }
    public static function get(string $slug): array
    {
        return self::all()[$slug] ?? throw new \InvalidArgumentException('Unknown contract');
    }
    /** A code can have several documented causes; retain resp_desc from the actual response. */
    public static function errorDescriptions(string $code): array
    {
        $source=json_decode(file_get_contents(__DIR__.'/../api_data/api_contract_data.json'),true,512,JSON_THROW_ON_ERROR);
        return array_values(array_map(static fn($row)=>$row['description'],array_filter($source['errors'],static fn($row)=>$row['code']===$code)));
    }
}
