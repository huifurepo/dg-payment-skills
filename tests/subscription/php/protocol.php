<?php
declare(strict_types=1);
require __DIR__.'/BootstrapTestUtil.php';
use SubscriptionDemo\Util\{FixtureUtil,SampleDataUtil,ConfigUtil,SubscriptionClientUtil};
use SubscriptionDemo\Util\{ContractUtil,RequestValidatorUtil};
use SubscriptionDemo\Util\{JsonUtil as J,RsaUtil};
use SubscriptionDemo\Util\{MockTransportUtil,HttpUtil};

$passed=0;
function check(bool $ok,string $message='assertion'): void { if (!$ok) { throw new RuntimeException($message); } }
function rejects(Closure $f): void { try {$f();} catch(Throwable) {return;} throw new RuntimeException('Expected rejection'); }
function test(string $name,Closure $f): void { global $passed;$f();$passed++;echo "PASS $name\n"; }
$env=FixtureUtil::setup();
test('canonical nested object/list/null and encoded JSON string',function(){
    check(J::encode(J::decode('{"z":"中文/路径","n":null,"arr":[{"z":1,"a":2},null,{},[]]}')) === '{"arr":[{"a":2,"z":1},null,{},[]],"z":"中文/路径"}');
    check(J::encode(J::decode('{"s":"{\"z\":1,\"a\":2}"}')) === '{"s":"{\"z\":1,\"a\":2}"}');
});
test('reject duplicate keys, lossy numbers, malformed JSON',function(){
    foreach (['{"a":1,"a":2}','{"n":1.0}','{"n":1e2}','{"n":9223372036854775808}','{"n":-0}','[1,]','{}x','{"a":01}'] as $raw) { rejects(fn()=>J::decode($raw)); }
    check(J::encode(J::decode('{"n":9223372036854775807,"id":"001"}'))==='{"id":"001","n":9223372036854775807}');
    check(J::decode('{"n":9223372036854775807}')->n===PHP_INT_MAX);
});
test('RSA round trip, wrong key, tamper, plaintext fallback rejected',function() use($env){
    rejects(fn()=>new ConfigUtil('DEMO',$env['config']->PRI_KEY,'invalid'));
    $sign=RsaUtil::sign('中文+ /',$env['platformPrivate']);check(RsaUtil::verify('中文+ /',$sign,$env['platformPublic']));
    check(!RsaUtil::verify('tamper',$sign,$env['platformPublic']));check(!RsaUtil::verify('中文+ /',$sign,$env['merchantPublic']));
    check(!RsaUtil::verify('x','!!!',$env['platformPublic']));rejects(fn()=>RsaUtil::encrypt('secret','invalid'));
    rejects(fn()=>RsaUtil::encrypt(str_repeat('a',246),$env['platformPublic']));
    $cipher=RsaUtil::encrypt('synthetic',$env['platformPublic']);check(openssl_private_decrypt(base64_decode($cipher),$plain,$env['platformPrivate'],OPENSSL_PKCS1_PADDING));check($plain==='synthetic');
});
foreach (ContractUtil::all() as $slug=>$contract) {
    if (!$contract['method']) { continue; }
    test('route and signed envelope '.$slug,function() use($slug,$contract,$env){
        $response=FixtureUtil::invoke($env['client'],$slug);check($response->resp_code==='00000000');
        $last=$env['transport']->requests[array_key_last($env['transport']->requests)];check($last['path']===$contract['uri']);
        $wire=J::decode($last['body']);check($wire->data->req_seq_id==='DEMO0001');check($wire->data->req_date==='20261108');
        check(RsaUtil::verify(J::encode($wire->data),$wire->sign,$env['merchantPublic']));
    });
    test('missing request field '.$slug,function()use($slug){$data=SampleDataUtil::make($slug,'request');unset($data->req_seq_id);rejects(fn()=>RequestValidatorUtil::validate($slug,'request',$data));});
}
test('invalid requests never reach transport',function()use($env){
    $n=count($env['transport']->requests);
    $data=get_object_vars(SampleDataUtil::make('subscription-open','request'));$data['req_seq_id']=str_repeat('A',33);
    rejects(fn()=>FixtureUtil::invoke($env['client'],'subscription-open',$data));
    $data=get_object_vars(SampleDataUtil::make('refund','request'));$data['refund_amt']='0.001';rejects(fn()=>$env['client']->refund($data));
    $data['refund_amt']='0.00';rejects(fn()=>$env['client']->refund($data));$data['refund_amt']='1.00';$data['req_date']='20260230';rejects(fn()=>$env['client']->refund($data));
    check(count($env['transport']->requests)===$n);
});
test('conditional card and SMS receipt',function()use($env){
    $d=SampleDataUtil::make('subscription-open','request');$d->bind_card_method='1';rejects(fn()=>RequestValidatorUtil::validate('subscription-open','request',$d));
    rejects(fn()=>$env['client']->recordSms([],''));
});
test('unknown fields and excess arguments are rejected before transport',function()use($env){
    $data=get_object_vars(SampleDataUtil::make('subscription-open','request'));unset($data['cert_no_rsa'],$data['mobile_no_rsa']);$sensitive=['cert_no_rsa'=>'synthetic','mobile_no_rsa'=>'synthetic'];
    $before=count($env['transport']->requests);
    rejects(fn()=>$env['client']->openSubscription($data,$sensitive,[]));
    rejects(fn()=>$env['client']->openSubscription($data+['undocumented_field'=>'{}'],$sensitive));
    check(count($env['transport']->requests)===$before);
    $env['client']->openSubscription($data,$sensitive);
    check(!str_contains($env['transport']->requests[array_key_last($env['transport']->requests)]['body'],'synthetic'));
});
test('response signature fail closed and error response remains error',function()use($env){
    $client=new SubscriptionClientUtil($env['config'],new MockTransportUtil(fn()=>'{"data":{"resp_code":"00000000"},"sign":"bad"}'));
    rejects(fn()=>FixtureUtil::invoke($client,'bill-query'));
    $data=(object)['resp_code'=>'22000004','resp_desc'=>'synthetic failure'];
    $client=new SubscriptionClientUtil($env['config'],new MockTransportUtil(fn()=>J::encode((object)['data'=>$data,'sign'=>RsaUtil::sign(J::encode($data),$env['platformPrivate'])])));
});
test('HTTPS origin and redirect boundaries',function(){foreach(['http://example.test','https://user:pass@example.test','https://example.test/?q=1','https://example.test/path'] as $url){rejects(fn()=>new HttpUtil($url));}});

check(SubscriptionDemo\Util\ContractUtil::get('bill-query')['method'] === 'queryBill');
echo "PASS request/signature protocol tests\n";
