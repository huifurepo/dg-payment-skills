<?php
declare(strict_types=1);
require __DIR__.'/BootstrapTestUtil.php';
use SubscriptionDemo\Util\{FixtureUtil,SampleDataUtil,SubscriptionClientUtil};
use SubscriptionDemo\Util\{RequestValidatorUtil,ContractUtil};
use SubscriptionDemo\Util\{JsonUtil as J,RsaUtil};
use SubscriptionDemo\Util\MockTransportUtil;

$passed=0;$failures=[];
function check(bool $ok): void { if (!$ok) { throw new RuntimeException('Assertion failed'); } }
function rejects(Closure $f): void { try {$f();} catch(Throwable) {return;} throw new RuntimeException('Expected rejection'); }
function test(string $name,Closure $f): void {
    global $passed,$failures;
    try {$f();$passed++;echo "PASS $name\n";}
    catch(Throwable $e){$failures[]=$name;echo "FAIL $name: ".get_class($e)."\n";}
}
$env=FixtureUtil::setup();
test('Fastjson control escapes use uppercase hex and escape DEL/C1',function(){
    $d=(object)['s'=>"\x0B\x0E\x7F\xC2\x85\xC2\x9F",'literal'=>'\\u000b'];
    check(J::encode($d)==='{"literal":"\\\\u000b","s":"\\u000B\\u000E\\u007F\\u0085\\u009F"}');
});
test('strict JSON rejects non-JSON trailing whitespace',function(){
    rejects(fn()=>J::decode("{}\0"));rejects(fn()=>J::decode("{}\x0b"));
    check(J::decode("{}\r\n\t ") instanceof stdClass);
});
test('bill list limit counts documented characters and dates remain calendar values',function(){
    $d=SampleDataUtil::make('subscription-open','request');$d->bill_nos=implode(';',array_map(fn($i)=>str_repeat('甲',28).sprintf('%02d',$i),range(1,63)));
    RequestValidatorUtil::validate('subscription-open','request',$d);
    $d->bill_nos=str_repeat('甲',2001);rejects(fn()=>RequestValidatorUtil::validate('subscription-open','request',$d));
    $d=SampleDataUtil::make('notify-deduction','push');$d->req_date='20260230';RequestValidatorUtil::validate('notify-deduction','push',$d);
});
test('signed response business identifiers are returned without coercion',function()use($env){
    foreach(['bill-query'=>['bill_no','WRONG'],'multiperiod-query'=>['multi_period_no','WRONG'],'subscription-open'=>['project_no','WRONG'],'refund'=>['refund_amt','2.00']] as $slug=>[$field,$bad]){
        $d=SampleDataUtil::make($slug,'response');$d->{$field}=$bad;
        $client=new SubscriptionClientUtil($env['config'],new MockTransportUtil(fn()=>J::encode((object)['data'=>$d,'sign'=>RsaUtil::sign(J::encode($d),$env['platformPrivate'])])));
        check(FixtureUtil::invoke($client,$slug)->{$field}===$bad);
    }
    $request=get_object_vars(SampleDataUtil::make('refund','request'));$request['refund_amt']='1.23';
    check(FixtureUtil::setup()['client']->refund($request)->refund_amt==='1.23');
});
test('refund error catalog preserves duplicate-code explanations',function(){
    $descriptions=ContractUtil::errorDescriptions('22000004');
    check(in_array('退款请求流水号已存在',$descriptions,true));check(in_array('账单号不存在',$descriptions,true));
    check(ContractUtil::errorDescriptions('UNKNOWN')===[]);
});
echo json_encode(['php'=>PHP_VERSION,'passed'=>$passed,'failed'=>$failures],JSON_THROW_ON_ERROR).PHP_EOL;
exit($failures ? 1 : 0);
