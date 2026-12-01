<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
interface TransportUtil { public function post(string $path, string $body, array $headers): string; }
