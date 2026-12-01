<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

final class RequestHeaderUtil
{
    public const SOURCE = 'jpt-x-skill-source';
    public const HUIFU_ID = 'jpt-x-skill-huifu_id';
    public const CONTENT_TYPE = 'application/json; charset=UTF-8';

    public static function defaultSource(): string
    {
        $version=json_decode(file_get_contents(__DIR__.'/../api_data/version_data.json'),true,512,JSON_THROW_ON_ERROR);
        $source=$version['source_prefix'].'/'.$version['version'];
        self::validateSource($source);
        return $source;
    }

    public static function resolve(?string $explicit=null): string
    {
        $source=$explicit ?? self::defaultSource();
        self::validateSource($source);
        return $source;
    }

    public static function validateSource(string $value): void
    {
        if ($value==='' || trim($value)!==$value || !preg_match('/^[\x20-\x7E]+$/D',$value)) {
            throw new \InvalidArgumentException('Skill source must be nonempty printable ASCII without surrounding whitespace');
        }
    }

    public static function validateSysId(string $value): void
    {
        if ($value==='' || strlen($value)>32 || trim($value)!==$value || !preg_match('/^[\x20-\x7E]+$/D',$value)) {
            throw new \InvalidArgumentException('sys_id must be 1-32 printable ASCII bytes without surrounding whitespace');
        }
    }

    public static function forRequest(string $source, string $sysId): array
    {
        self::validateSource($source);
        self::validateSysId($sysId);
        return ['Content-Type'=>self::CONTENT_TYPE,self::SOURCE=>$source,self::HUIFU_ID=>$sysId];
    }

    /** Validate before I/O, including case-insensitive duplicates; never silently drop a header. */
    public static function wireLines(array $headers, string $body): array
    {
        $normalized=[];$lines=[];
        foreach ($headers as $name=>$value) {
            if (!is_string($name) || !preg_match('/^[A-Za-z0-9_-]+$/D',$name) || !is_string($value) || !preg_match('/^[\x20-\x7E]*$/D',$value)) {
                throw new \InvalidArgumentException('Invalid HTTP header');
            }
            $key=strtolower($name);
            if (array_key_exists($key,$normalized)) { throw new \InvalidArgumentException('Duplicate HTTP header'); }
            $normalized[$key]=$value;$lines[]=$name.': '.$value;
        }
        if (!array_key_exists(self::SOURCE,$normalized)) { throw new \InvalidArgumentException('Missing skill source header'); }
        self::validateSource($normalized[self::SOURCE]);
        if (!array_key_exists(self::HUIFU_ID,$normalized)) { throw new \InvalidArgumentException('Missing skill huifu_id header'); }
        self::validateSysId($normalized[self::HUIFU_ID]);
        $envelope=\SubscriptionDemo\Util\JsonUtil::decode($body);
        if (!$envelope instanceof \stdClass || !is_string($envelope->sys_id ?? null) || $normalized[self::HUIFU_ID]!==$envelope->sys_id) {
            throw new \InvalidArgumentException('Skill huifu_id header must equal envelope sys_id');
        }
        if (($normalized['content-type'] ?? null)!==self::CONTENT_TYPE) { throw new \InvalidArgumentException('Expected JSON UTF-8 Content-Type'); }
        return $lines;
    }
}
