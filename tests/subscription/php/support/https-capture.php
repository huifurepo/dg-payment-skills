<?php
declare(strict_types=1);
require __DIR__.'/../BootstrapTestUtil.php';
use SubscriptionDemo\Util\{SampleDataUtil};
use SubscriptionDemo\Util\ContractUtil;
use SubscriptionDemo\Util\{JsonUtil as J,RsaUtil};

// Test-only HTTPS endpoint; all keys and captured requests are synthetic temporary files.
[$script,$dir,$expected]=$argv;
$settings=json_decode(file_get_contents($dir.'/settings.json'),true,512,JSON_THROW_ON_ERROR);
$context=stream_context_create(['ssl'=>['local_cert'=>$dir.'/server.pem','local_pk'=>$dir.'/tls-key.pem','verify_peer'=>false]]);
$server=stream_socket_server('tls://127.0.0.1:0',$errno,$error,STREAM_SERVER_BIND|STREAM_SERVER_LISTEN,$context);
if (!$server) { throw new RuntimeException('Could not start test HTTPS server'); }
file_put_contents($dir.'/ready',stream_socket_get_name($server,false));
$received=0;
while ($received<(int)$expected) {
    // A deliberately untrusted client probe may abort TLS before sending any HTTP request.
    $socket=@stream_socket_accept($server,15);
    if (!$socket) { continue; }
    stream_set_timeout($socket,10);
    $start=fgets($socket);
    if ($start===false) { fclose($socket);continue; }
    if (!preg_match('~^POST ([^ ]+) HTTP/1\.[01]\r?\n$~D',$start,$match)) { throw new RuntimeException('Invalid test request line'); }
    $path=$match[1];$headers=[];
    while (($line=fgets($socket))!==false && trim($line)!=='') {
        [$name,$value]=explode(':',$line,2);$headers[strtolower($name)][]=trim($value);
    }
    if (isset($headers['expect'])) { fwrite($socket,"HTTP/1.1 100 Continue\r\n\r\n"); }
    $length=(int)($headers['content-length'][0] ?? 0);$body='';
    if ($length<1 || $length>1048576) { throw new RuntimeException('Unexpected test body size'); }
    while (strlen($body)<$length) {
        $part=fread($socket,$length-strlen($body));
        if ($part===false || $part==='') { throw new RuntimeException('Incomplete test body'); }
        $body.=$part;
    }
    $request=J::decode($body);
    if (!RsaUtil::verify(J::encode($request->data),$request->sign,$settings['merchant_public'])) { throw new RuntimeException('Test server rejected request signature'); }
    $slug=null;
    foreach (ContractUtil::all() as $name=>$contract) { if ($contract['uri']===$path) { $slug=$name;break; } }
    if ($slug===null) { throw new RuntimeException('Unexpected test path'); }
    $data=SampleDataUtil::make($slug,'response');
    foreach (['req_date','req_seq_id','project_no','multi_period_no','bill_no','template_id','refund_amt'] as $name) {
        if (property_exists($data,$name) && isset($request->data->{$name})) { $data->{$name}=$request->data->{$name}; }
    }
    file_put_contents($dir.'/capture.jsonl',json_encode(['operation'=>$slug,'headers'=>$headers,'body'=>$body],JSON_THROW_ON_ERROR)."\n",FILE_APPEND);
    $response=J::encode((object)['data'=>$data,'sign'=>RsaUtil::sign(J::encode($data),$settings['platform_private'])]);
    fwrite($socket,"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: ".strlen($response)."\r\n\r\n".$response);
    fclose($socket);$received++;
}
fclose($server);
