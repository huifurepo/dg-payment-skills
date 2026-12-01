<?php
declare(strict_types=1);
require __DIR__.'/../BootstrapTestUtil.php';
use SubscriptionDemo\Util\{ConfigUtil,FixtureUtil,SubscriptionClientUtil};
use SubscriptionDemo\Util\ContractUtil;
use SubscriptionDemo\Util\HttpUtil;

[$script,$dir,$mode]=$argv;
$s=json_decode(file_get_contents($dir.'/settings.json'),true,512,JSON_THROW_ON_ERROR);
$config=new ConfigUtil($mode==='sys-id' ? '00042-Ab_C' : 'DEMO-SYSTEM',$s['merchant_private'],$s['platform_public'],skillSource:$mode==='override' ? $s['override'] : null);
$client=new SubscriptionClientUtil($config,new HttpUtil('https://'.file_get_contents($dir.'/ready')));
if ($mode==='untrusted') {
    try { FixtureUtil::invoke($client,'subscription-query'); }
    catch (RuntimeException) { echo "PASS untrusted TLS certificate rejected\n";exit(0); }
    throw new RuntimeException('TLS certificate verification was bypassed');
}
foreach (ContractUtil::all() as $slug=>$contract) {
    if ($contract['method'] && ($mode==='all' || $slug==='subscription-query')) { FixtureUtil::invoke($client,$slug); }
}
echo "PASS HTTPS client $mode\n";
