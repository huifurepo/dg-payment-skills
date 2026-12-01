<?php
declare(strict_types=1);
require __DIR__.'/BootstrapTestUtil.php';
use SubscriptionDemo\Util\{FixtureUtil,SampleDataUtil,SubscriptionClientUtil,ConfigUtil};
use SubscriptionDemo\Util\{JsonUtil as J,DecimalNumberUtil,RsaUtil};
use SubscriptionDemo\Util\RequestValidatorUtil;
use SubscriptionDemo\Util\MockTransportUtil;

function decimalCheck(bool $ok): void { if (!$ok) { throw new RuntimeException('Decimal response assertion failed'); } }
function decimalReject(Closure $call, string $contains=''): void {
    try { $call(); } catch (Throwable $e) { decimalCheck($contains==='' || str_contains($e->getMessage(),$contains)); return; }
    throw new RuntimeException('Expected rejection');
}
$fixture=json_decode(file_get_contents(__DIR__.'/../test_data/decimal_response_vectors_data.json'),true,512,JSON_THROW_ON_ERROR);
foreach ($fixture['cases'] as $case) {
    $canonical=J::encode(J::decodeResponse($case['input']));
    decimalCheck($canonical===$case['canonical']);
    decimalCheck(RsaUtil::verify($canonical,$case['signature'],$fixture['public_key']));
    decimalCheck(!RsaUtil::verify($canonical.'x',$case['signature'],$fixture['public_key']));
}
$env=FixtureUtil::setup();$case=$fixture['cases'][0];
$wire='{"data":'.$case['input'].',"sign":'.json_encode($case['signature']).'}';
$config=new ConfigUtil('DEMO-SYSTEM',$env['config']->PRI_KEY,$fixture['public_key']);
$call=static fn(string $raw,ConfigUtil $c)=>FixtureUtil::invoke(new SubscriptionClientUtil($c,new MockTransportUtil(fn()=>$raw)),'bill-query');
$result=$call($wire,$config);
decimalCheck($result->bill_amt->canonical()==='0.01' && $result->charge_amt->canonical()==='0.01' && $result->wait_charge_amt->canonical()==='0.00' && $result->knock_off_amt==='0.00' && $result->status==='REFUND');
decimalReject(fn()=>$call($wire,$env['config']),'Response signature invalid');
decimalReject(fn()=>$call(str_replace('"bill_amt":0.01','"bill_amt":0.02',$wire),$config),'Response signature invalid');
decimalReject(fn()=>$call(str_replace('"bill_amt":0.01','"bill_amt":0.001',$wire),$config),'Response signature invalid');
decimalReject(fn()=>$call(str_replace('"wait_charge_amt":0.00','"wait_charge_amt":0.0',$wire),$config),'Response signature invalid');
decimalReject(fn()=>$call(str_replace('"knock_off_amt":"0.00"','"knock_off_amt":"0.01"',$wire),$config),'Response signature invalid');
$data=SampleDataUtil::make('bill-query','response');$data->wait_charge_amt='0.00';
$signed=static fn(\stdClass $d)=>J::encode((object)['data'=>$d,'sign'=>RsaUtil::sign(J::encode($d),$env['platformPrivate'])]);
foreach (['0.00','1.0','1.2300','99999999999.99','0.001','-0.01','100000000000.00'] as $raw) {
    $data->bill_amt=new DecimalNumberUtil($raw);$data->charge_amt=0;
    $r=$call($signed($data),$env['config']);decimalCheck($r->bill_amt->canonical()===$raw && $r->charge_amt===0);
}
foreach ([(object)[],(object)['contact_name'=>null,'req_date'=>'not-a-date','bill_no'=>123,'status'=>[],'bill_amt'=>true,'extra'=>['x']]] as $partial) {
    $result=$call($signed($partial),$env['config']);decimalCheck(J::encode($result)===J::encode($partial));
    RequestValidatorUtil::validate('bill-query','response',$result);
}
foreach (['1e-2','-0','-0.00','NaN','Infinity','01.00','1.','{"x":0.01,"x":0.02}',str_repeat('1',127).'.00','9223372036854775808'] as $raw) { decimalReject(fn()=>J::decodeResponse($raw)); }
decimalReject(fn()=>J::decode('{"bill_amt":0.01}'));
decimalReject(fn()=>J::encode(0.01));
$request=SampleDataUtil::make('refund','request');$request->refund_amt=new DecimalNumberUtil('0.01');
decimalReject(fn()=>RequestValidatorUtil::validate('refund','request',$request),'Expected string');
$nested=(object)['multi_period_total_amt'=>new DecimalNumberUtil('1.20'),'multi_period_info_details'=>[(object)['bill_amt'=>new DecimalNumberUtil('1.200'),'bill_no'=>123]],'knock_off_amt'=>new DecimalNumberUtil('0.00')];
$result=$call($signed($nested),$env['config']);
decimalCheck(J::encode($result)===J::encode($nested));
$request=SampleDataUtil::make('subscription-open','request');$request->alias_labels='old';
decimalReject(fn()=>RequestValidatorUtil::validate('subscription-open','request',$request),'Unknown request field');
echo "PASS original-Java decimal vectors and response boundaries\n";
