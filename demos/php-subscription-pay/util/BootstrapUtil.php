<?php
declare(strict_types=1);
// 所有共用类都直接放在 util，不需要 Composer 或 src 层。
spl_autoload_register(static function (string $class): void {
    $prefix = 'SubscriptionDemo\\Util\\';
    if (str_starts_with($class, $prefix)) {
        $name = substr($class, strlen($prefix));
        if (!str_contains($name, '\\') && is_file(__DIR__.'/'.$name.'.php')) {
            require_once __DIR__.'/'.$name.'.php';
        }
    }
});
