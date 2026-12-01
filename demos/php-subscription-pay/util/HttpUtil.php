<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
use SubscriptionDemo\Util\RequestHeaderUtil;
final class HttpUtil implements TransportUtil
{
    public function __construct(private string $baseUrl)
    {
        $parts = parse_url($baseUrl);
        if (!$parts || ($parts['scheme'] ?? '') !== 'https' || empty($parts['host']) || isset($parts['user']) || isset($parts['pass']) || isset($parts['query']) || isset($parts['fragment']) || !in_array($parts['path'] ?? '', ['', '/'], true)) {
            throw new \InvalidArgumentException('Explicit HTTPS origin required');
        }
    }
    public function post(string $path, string $body, array $headers): string
    {
        if (!preg_match('~^/kac-institutepay-ser/api/[a-zA-Z0-9/]+$~D', $path)) { throw new \InvalidArgumentException('Invalid API path'); }
        $wireHeaders=RequestHeaderUtil::wireLines($headers, $body);
        $curl = curl_init(rtrim($this->baseUrl, '/') . $path);
        curl_setopt_array($curl, [CURLOPT_POST=>true, CURLOPT_POSTFIELDS=>$body,
            CURLOPT_HTTPHEADER=>$wireHeaders, CURLOPT_RETURNTRANSFER=>true,
            CURLOPT_SSL_VERIFYPEER=>true, CURLOPT_SSL_VERIFYHOST=>2, CURLOPT_FOLLOWLOCATION=>false,
            CURLOPT_CONNECTTIMEOUT=>5, CURLOPT_TIMEOUT=>20, CURLOPT_PROTOCOLS=>CURLPROTO_HTTPS]);
        try {
            $response = curl_exec($curl);
            if ($response === false) { throw new \RuntimeException('TransportUtil failed; query original request before retrying'); }
            if (curl_getinfo($curl, CURLINFO_RESPONSE_CODE) !== 200) { throw new \RuntimeException('Non-200 HTTP response'); }
            return $response;
        } finally { curl_close($curl); }
    }
}
