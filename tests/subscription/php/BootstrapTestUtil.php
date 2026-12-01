<?php
declare(strict_types=1);
define('DEMO_ROOT', getenv('SUBSCRIPTION_DEMO_ROOT') ?: dirname(__DIR__, 3).'/demos/php-subscription-pay');
require_once DEMO_ROOT.'/util/BootstrapUtil.php';
require_once __DIR__.'/SampleDataUtil.php';
require_once __DIR__.'/FixtureUtil.php';
