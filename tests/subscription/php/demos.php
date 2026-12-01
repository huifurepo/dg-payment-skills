<?php
declare(strict_types=1);
require __DIR__.'/BootstrapTestUtil.php';
use SubscriptionDemo\Util\{DemoUtil,ConfigUtil,FixtureUtil,JsonUtil,RsaUtil,AsynNotifyUtil};
function checkDemo(bool $ok): void { if (!$ok) { throw new RuntimeException('Demo test failed'); } }
function rejectDemo(callable $call): void { try { $call(); } catch (Throwable) { return; } throw new RuntimeException('Expected rejection'); }
$cases=json_decode(file_get_contents(__DIR__.'/../test_data/scenario_data.json'),true,512,JSON_THROW_ON_ERROR)['cases'];
checkDemo(count($cases)===23);
foreach ($cases as $row) {
    $class=$row['class'];
    require_once DEMO_ROOT.'/demo/'.$class.'.php';
    $call='SubscriptionDemo\\Demo\\'.$class.'\\scenario_'.str_replace('-','_',$row['scenario']);
    $example=new DemoUtil();$response=$call($example);
    checkDemo(count($example->mock->requests)===1);
    $request=$example->mock->requests[0];$envelope=JsonUtil::decode($request['body']);
    checkDemo($request['headers']['jpt-x-skill-huifu_id']===$envelope->sys_id);
    checkDemo($request['headers']['jpt-x-skill-source']==='hfss/1.0.0');
    checkDemo(!str_contains($request['body'],'SYNTHETIC-'));
    foreach ($row['request_fields'] as $field=>$value) { checkDemo($envelope->data->{$field}===$value); }
    foreach ($row['response_fields'] as $field=>$value) { checkDemo($response->{$field}===$value); }
    foreach ([(object)[],(object)['resp_code'=>'00000000','status'=>[],'trans_stat'=>9,'bind_status'=>(object)[],'agreement_url'=>false,'new_field'=>true]] as $override) {
        $example->responseOverride=$override;checkDemo(JsonUtil::encode($call($example))===JsonUtil::encode($override));
    }
}
$fixture=FixtureUtil::setup();
$values=['PRI_KEY'=>$fixture['config']->PRI_KEY,'SYS_PUB_KEY'=>$fixture['platformPublic'],'appId'=>'ORIGINAL-APP',
    'projectNo'=>'REAL-PROJECT','templateId'=>'REAL-TEMPLATE','huifuId'=>'REAL-MERCHANT','host'=>'localhost:9443'];
$previous=[];
try {
    foreach ($values as $name=>$value) { $previous[$name]=getenv($name);putenv($name.'='.$value); }
    putenv('appId=0');checkDemo(ConfigUtil::fromEnv()->appId==='0');putenv('appId=ORIGINAL-APP');
    $config=ConfigUtil::fromEnv();
    checkDemo($config->appId==='ORIGINAL-APP' && $config->projectNo==='REAL-PROJECT' && $config->templateId==='REAL-TEMPLATE');
    checkDemo($config->huifuId==='REAL-MERCHANT' && $config->baseUrl()==='https://localhost:9443');
    $example=new DemoUtil(['data'=>[]],$config,$fixture['transport']);
    checkDemo($example->business(['project_no'=>'MOCK','template_id'=>'MOCK','card_name'=>'MOCK'])===['project_no'=>'REAL-PROJECT','template_id'=>'REAL-TEMPLATE']);
    rejectDemo(fn()=>new DemoUtil(['data'=>[],'extensions'=>[]],$config,$fixture['transport']));
    require_once DEMO_ROOT.'/demo/CommonAsynDemo.php';
    $raw='{ "msg_type":"BindCard", "project_no":"REAL-PROJECT", "literal":"+/%20中文" }';
    $form=['resp_data'=>$raw,'sign'=>RsaUtil::sign($raw,$fixture['platformPrivate'])];
    $process='SubscriptionDemo\Demo\CommonAsynDemo\processAsynResult';
    checkDemo(str_starts_with($process($form,fn()=>true),'RECV_ORD_ID_'));
    rejectDemo(fn()=>$process($form,fn()=>false));rejectDemo(fn()=>$process($form,fn()=>1));
    rejectDemo(fn()=>$process(['resp_data'=>$raw.' ','sign'=>$form['sign']],fn()=>throw new RuntimeException('Business must not run')));
    rejectDemo(fn()=>$process(['resp_data'=>[],'sign'=>$form['sign']],fn()=>true));
    rejectDemo(fn()=>$process([],fn()=>true));
} finally {
    foreach ($previous as $name=>$value) { $value===false?putenv($name):putenv($name.'='.$value); }
}
$notifications=json_decode(file_get_contents(__DIR__.'/../test_data/notification_data.json'),true,512,JSON_THROW_ON_ERROR);
foreach ($notifications as $row) {
    require_once DEMO_ROOT.'/demo/'.$row['class'].'.php';
    $namespace='SubscriptionDemo\\Demo\\'.$row['class'];
    $run=$namespace.'\\runScenario';$receive=$namespace.'\\receive';
    checkDemo(str_starts_with($run('success'),'RECV_ORD_ID_'));
    rejectDemo(fn()=>$run('business-failed'));rejectDemo(fn()=>$run('invalid-signature'));
    $raw='{ "literal":"+/%20%2B&中文", "amount":0.00, "msg_type":'.json_encode($row['type']).'}';
    $sign=RsaUtil::sign($raw,$fixture['platformPrivate']);$called=0;
    $business=static function(stdClass $data)use(&$called): bool { $called++;checkDemo(JsonUtil::encode($data->amount)==='0.00');return true; };
    checkDemo(str_starts_with($receive($raw,$sign,$fixture['platformPublic'],$business),'RECV_ORD_ID_'));
    rejectDemo(fn()=>$receive($raw.' ',$sign,$fixture['platformPublic'],$business));
    rejectDemo(fn()=>$receive($raw,'eA==',$fixture['platformPublic'],$business));checkDemo($called===1);
    rejectDemo(fn()=>$receive($raw,$sign,$fixture['platformPublic'],fn()=>false));
    rejectDemo(fn()=>$receive($raw,$sign,$fixture['platformPublic'],fn()=>throw new RuntimeException('fail')));
}
$raw=JsonUtil::encode((object)['msg_type'=>'BindCard','project_no'=>'OTHER']);
rejectDemo(fn()=>AsynNotifyUtil::handle($raw,RsaUtil::sign($raw,$fixture['platformPrivate']),$fixture['platformPublic'],fn()=>true,'EXPECTED'));
echo "PASS 23 API scenes, original configuration names, five notification types and fail-closed ACK\n";
