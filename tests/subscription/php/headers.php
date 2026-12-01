<?php
declare(strict_types=1);
require __DIR__.'/BootstrapTestUtil.php';
use SubscriptionDemo\Util\{ConfigUtil,FixtureUtil,RequestHeaderUtil,SubscriptionClientUtil};
use SubscriptionDemo\Util\ContractUtil;
use SubscriptionDemo\Util\JsonUtil as J;
use SubscriptionDemo\Util\{HttpUtil,MockTransportUtil};

$passed=0;
function check(bool $ok): void { if (!$ok) { throw new RuntimeException('Header test failed'); } }
function rejects(Closure $f): void {
    try { $f(); } catch (InvalidArgumentException) { return; }
    throw new RuntimeException('Expected header rejection before network I/O');
}
function test(string $name,Closure $f): void { global $passed;$f();$passed++;echo "PASS $name\n"; }
$previous=getenv('HUIFU_SKILL_SOURCE');putenv('HUIFU_SKILL_SOURCE');
$dir=sys_get_temp_dir().'/kac-headers-'.bin2hex(random_bytes(8));mkdir($dir,0700);$server=null;
try {
    $env=FixtureUtil::setup();
    $config=fn(?string $source=null)=>new ConfigUtil('DEMO-SYSTEM',$env['config']->PRI_KEY,$env['platformPublic'],skillSource:$source);
    $override='hfps/1.6.0;hfms/1.2.0;hfss/1.0.0';
    test('default source is automatic and explicit configuration has priority',function()use($config,$override){
        check($config()->skillSource===RequestHeaderUtil::defaultSource());
        check($config()->skillSource==='hfss/1.0.0');
        putenv('HUIFU_SKILL_SOURCE='.$override);check($config()->skillSource==='hfss/1.0.0');
        check($config('custom/2.1.0')->skillSource==='custom/2.1.0');putenv('HUIFU_SKILL_SOURCE');
    });
    test('empty or unsafe explicit/environment values never silently fall back',function()use($config){
        foreach (['',' ',' hfss/1.0.0','hfss/1.0.0 ',"hfss/1.0.0\r\nInjected: yes","hfss/1.0.0\t",'来源/1.0.0'] as $bad) {
            rejects(fn()=>$config($bad));putenv('HUIFU_SKILL_SOURCE='.$bad);check($config()->skillSource==='hfss/1.0.0');putenv('HUIFU_SKILL_SOURCE');
        }
    });
    test('all nine mock requests carry source and matching sys_id headers',function()use($env){
        foreach(ContractUtil::all() as $slug=>$contract) { if($contract['method']) { FixtureUtil::invoke($env['client'],$slug); } }
        check(count($env['transport']->requests)===9);
        foreach($env['transport']->requests as $r) {
            check($r['headers'][RequestHeaderUtil::SOURCE]==='hfss/1.0.0');
            $body=J::decode($r['body']);check(!property_exists($body,RequestHeaderUtil::SOURCE) && !property_exists($body->data,RequestHeaderUtil::SOURCE));
            check($r['headers'][RequestHeaderUtil::HUIFU_ID]===$body->sys_id && $body->sys_id==='DEMO-SYSTEM');
            check(!property_exists($body,RequestHeaderUtil::HUIFU_ID) && !property_exists($body->data,RequestHeaderUtil::HUIFU_ID));
        }
    });
    test('override only changes the header and preserves the signed envelope bytes',function()use($env,$config,$override){
        FixtureUtil::invoke($env['client'],'subscription-query');$before=$env['transport']->requests[array_key_last($env['transport']->requests)];
        $client=new SubscriptionClientUtil($config($override),$env['transport']);FixtureUtil::invoke($client,'subscription-query');
        $after=$env['transport']->requests[array_key_last($env['transport']->requests)];
        check($before['body']===$after['body']);check($after['headers'][RequestHeaderUtil::SOURCE]===$override);
        check($after['headers'][RequestHeaderUtil::HUIFU_ID]==='DEMO-SYSTEM');
    });
    test('system IDs are copied verbatim and do not alter data or its signature',function()use($env){
        FixtureUtil::invoke($env['client'],'subscription-query');
        $before=J::decode($env['transport']->requests[array_key_last($env['transport']->requests)]['body']);
        foreach(['0','00042-Ab_C',str_repeat('A',32)] as $id) {
            $client=new SubscriptionClientUtil(new ConfigUtil($id,$env['config']->PRI_KEY,$env['platformPublic'],'OTHER-PRODUCT'),$env['transport']);
            FixtureUtil::invoke($client,'subscription-query');$r=$env['transport']->requests[array_key_last($env['transport']->requests)];$body=J::decode($r['body']);
            check($r['headers'][RequestHeaderUtil::HUIFU_ID]===$id && $body->sys_id===$id);
            check(J::encode($body->data)===J::encode($before->data) && $body->sign===$before->sign);
        }
        foreach(['',str_repeat('A',33),' leading','trailing ',"sys\r\nInjected: yes","sys\t",'系统',"sys\x7f"] as $id) {
            rejects(fn()=>new ConfigUtil($id,$env['config']->PRI_KEY,$env['platformPublic']));
        }
    });
    test('missing empty and duplicate source headers are rejected by both transports',function(){
        $mock=new MockTransportUtil(fn()=>throw new RuntimeException('Invalid request reached handler'));
        $curl=new HttpUtil('https://127.0.0.1:1');
        foreach([[],['Content-Type'=>RequestHeaderUtil::CONTENT_TYPE],['Content-Type'=>RequestHeaderUtil::CONTENT_TYPE,RequestHeaderUtil::SOURCE=>''],[...RequestHeaderUtil::forRequest('hfss/1.0.0','DEMO-SYSTEM'),'Jpt-X-Skill-Source'=>'other/1.0.0']] as $headers) {
            foreach([$mock,$curl] as $transport) { rejects(fn()=>$transport->post('/kac-institutepay-ser/api/subscription/query','{}',$headers)); }
        }
        check($mock->requests===[]);
    });
    test('missing duplicate invalid and mismatched sys_id headers fail before I/O',function(){
        $mock=new MockTransportUtil(fn()=>throw new RuntimeException('Invalid request reached handler'));
        $curl=new HttpUtil('https://127.0.0.1:1');$good=RequestHeaderUtil::forRequest('hfss/1.0.0','DEMO-SYSTEM');
        $missing=$good;unset($missing[RequestHeaderUtil::HUIFU_ID]);
        $bad=[$missing,[...$good,'JPT-X-SKILL-HUIFU_ID'=>'DEMO-SYSTEM']];
        foreach(['','OTHER',"sys\r\nX: 1",' leading','系统',str_repeat('A',33)] as $value){$bad[]=[...$good,RequestHeaderUtil::HUIFU_ID=>$value];}
        foreach($bad as $headers){foreach([$mock,$curl] as $transport){rejects(fn()=>$transport->post('/kac-institutepay-ser/api/subscription/query','{"sys_id":"DEMO-SYSTEM"}',$headers));}}
        foreach(['{}','{"data":{"sys_id":"DEMO-SYSTEM"}}','{"sys_id":0}','{"sys_id":null}'] as $body){foreach([$mock,$curl] as $transport){rejects(fn()=>$transport->post('/kac-institutepay-ser/api/subscription/query',$body,$good));}}
        check($mock->requests===[]);
        check(count(RequestHeaderUtil::wireLines(['Content-Type'=>RequestHeaderUtil::CONTENT_TYPE,'JPT-X-SKILL-SOURCE'=>'hfss/1.0.0','JPT-X-SKILL-HUIFU_ID'=>'0'],'{"sys_id":"0"}'))===3);
    });
    file_put_contents($dir.'/settings.json',json_encode(['merchant_private'=>$env['config']->PRI_KEY,'merchant_public'=>$env['merchantPublic'],'platform_private'=>$env['platformPrivate'],'platform_public'=>$env['platformPublic'],'override'=>$override],JSON_THROW_ON_ERROR));
    file_put_contents($dir.'/openssl.cnf',"[req]\ndistinguished_name=subject\n[subject]\n[extensions]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,digitalSignature,keyEncipherment,keyCertSign\nextendedKeyUsage=serverAuth\nsubjectAltName=IP:127.0.0.1\n");
    $key=openssl_pkey_new(['private_key_bits'=>2048,'private_key_type'=>OPENSSL_KEYTYPE_RSA]);
    $csr=openssl_csr_new(['commonName'=>'127.0.0.1'],$key,['config'=>$dir.'/openssl.cnf','digest_alg'=>'sha256']);
    $cert=openssl_csr_sign($csr,null,$key,1,['config'=>$dir.'/openssl.cnf','x509_extensions'=>'extensions','digest_alg'=>'sha256']);
    check($cert!==false);check(openssl_x509_export_to_file($cert,$dir.'/server.pem'));check(openssl_pkey_export_to_file($key,$dir.'/tls-key.pem'));
    $childEnv=getenv();unset($childEnv['HUIFU_SKILL_SOURCE']);
    $server=proc_open([PHP_BINARY,__DIR__.'/support/https-capture.php',$dir,'11'],[0=>['pipe','r'],1=>['file',$dir.'/server.log','a'],2=>['file',$dir.'/server.log','a']],$pipes,null,$childEnv);
    check(is_resource($server));fclose($pipes[0]);
    for($i=0;$i<200 && !is_file($dir.'/ready');$i++){usleep(20000);}
    check(is_file($dir.'/ready'));
    $runClient=static function(string $mode,bool $trust)use($dir,$childEnv):void{
        $p=proc_open([PHP_BINARY,'-d','curl.cainfo='.($trust ? $dir.'/server.pem' : ''),__DIR__.'/support/https-client.php',$dir,$mode],[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes,null,$childEnv);
        fclose($pipes[0]);$out=stream_get_contents($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[1]);fclose($pipes[2]);
        if(proc_close($p)!==0 || $err!=='') { throw new RuntimeException('HTTPS test client failed: '.$out.$err); }
    };
    test('HTTPS transport still rejects an untrusted certificate',fn()=>$runClient('untrusted',false));
    test('real HTTPS captures all nine default headers and the exact override',function()use($runClient,$dir,$override){
        $runClient('all',true);$runClient('override',true);$runClient('sys-id',true);
        $rows=array_map(static fn($line)=>json_decode($line,true,512,JSON_THROW_ON_ERROR),file($dir.'/capture.jsonl',FILE_IGNORE_NEW_LINES));
        check(count($rows)===11);$paths=[];$queryBody=null;
        foreach($rows as $i=>$row) {
            check($row['headers'][RequestHeaderUtil::SOURCE]===[$i===9 ? $override : 'hfss/1.0.0']);
            $body=J::decode($row['body']);check($row['headers'][RequestHeaderUtil::HUIFU_ID]===[$body->sys_id]);
            check($body->sys_id===($i===10 ? '00042-Ab_C' : 'DEMO-SYSTEM'));
            if($i<9){$paths[]=$row['operation'];if($row['operation']==='subscription-query'){$queryBody=$row['body'];}}
            elseif($i===9) {check($row['body']===$queryBody);}
            else {$query=J::decode($queryBody);check(J::encode($body->data)===J::encode($query->data) && $body->sign===$query->sign);}
            check(!str_contains($row['body'],RequestHeaderUtil::SOURCE));
            check(!str_contains($row['body'],RequestHeaderUtil::HUIFU_ID));
        }
        check(count(array_unique($paths))===9);
    });
    check(proc_close($server)===0);$server=null;
    echo json_encode(['php'=>PHP_VERSION,'passed'=>$passed,'https_requests_captured'=>11],JSON_THROW_ON_ERROR).PHP_EOL;
} finally {
    if(is_resource($server)){proc_terminate($server);proc_close($server);}
    foreach(glob($dir.'/*') as $file){unlink($file);}rmdir($dir);
    $previous===false ? putenv('HUIFU_SKILL_SOURCE') : putenv('HUIFU_SKILL_SOURCE='.$previous);
}
