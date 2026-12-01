<?php
declare(strict_types=1);
require __DIR__.'/BootstrapTestUtil.php';
use SubscriptionDemo\Util\{JsonUtil as J,RsaUtil};
use SubscriptionDemo\Util\FixtureUtil;
[$script,$mode,$dir]=$argv;
if ($mode==='generate') {
    umask(0077);[$private,$public]=FixtureUtil::keys();file_put_contents($dir.'/private.pem',$private);file_put_contents($dir.'/public.pem',$public);
    $vectors=json_decode(file_get_contents(__DIR__.'/../test_data/crypto_vectors_data.json'),true,512,JSON_THROW_ON_ERROR);
    $inputs=array_column($vectors,'input');
    $canonical=array_map(fn($input)=>J::encode(J::decode($input)),$inputs);
    if ($canonical!==array_column($vectors,'canonical')) { throw new RuntimeException('Fixed canonical vectors changed'); }
    file_put_contents($dir.'/php.json',json_encode(['inputs'=>$inputs,'canonical'=>$canonical,'signature'=>RsaUtil::sign($canonical[0],$private),'cipher'=>RsaUtil::encrypt('synthetic 中文',$public)],JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR));
} else {
    $java=json_decode(file_get_contents($dir.'/java.json'),true,512,JSON_THROW_ON_ERROR);$php=json_decode(file_get_contents($dir.'/php.json'),true,512,JSON_THROW_ON_ERROR);
    if ($java['canonical']!==$php['canonical'] || !RsaUtil::verify($php['canonical'][0],$java['signature'],file_get_contents($dir.'/public.pem'))) { throw new RuntimeException('Java/PHP canonical/signature mismatch'); }
    if (!openssl_private_decrypt(base64_decode($java['cipher']),$plain,file_get_contents($dir.'/private.pem'),OPENSSL_PKCS1_PADDING) || $plain!=='synthetic 中文') { throw new RuntimeException('Java cipher incompatible'); }
    echo "PASS Java/PHP canonical bytes, signatures and RSA encryption in both directions\n";
}
