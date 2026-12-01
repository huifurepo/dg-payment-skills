<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
use SubscriptionDemo\Util\RequestHeaderUtil;
final class MockTransportUtil implements TransportUtil
{
    public array $requests = [];
    public function __construct(private \Closure $handler) {}
    public function post(string $path, string $body, array $headers): string
    {
        RequestHeaderUtil::wireLines($headers, $body);
        $this->requests[] = ['path'=>$path, 'body'=>$body,'headers'=>$headers];
        return ($this->handler)($path, $body, $headers);
    }
}
