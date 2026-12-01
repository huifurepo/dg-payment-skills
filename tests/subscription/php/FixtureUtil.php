<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
use SubscriptionDemo\Util\ContractUtil;
use SubscriptionDemo\Util\{JsonUtil,RsaUtil};
use SubscriptionDemo\Util\MockTransportUtil;
final class FixtureUtil
{
    public static function keys(): array
    {
        return \SubscriptionDemo\Util\DemoUtil::temporaryKeys();
    }

    public static function setup(): array
    {
        [$merchantPrivate,$merchantPublic]=self::keys();[$platformPrivate,$platformPublic]=self::keys();
        $transport=new MockTransportUtil(static function(string $path,string $body) use ($merchantPublic,$platformPrivate): string {
            $request=JsonUtil::decode($body);
            if (!RsaUtil::verify(JsonUtil::encode($request->data),$request->sign,$merchantPublic)) { throw new \RuntimeException('Mock rejected request signature'); }
            $slug=null;
            foreach (ContractUtil::all() as $name=>$contract) { if ($contract['uri']===$path) { $slug=$name;break; } }
            if ($slug===null) { throw new \RuntimeException('Mock route missing'); }
            $response=SampleDataUtil::make($slug,'response');
            foreach (['req_date','req_seq_id','project_no','multi_period_no','bill_no','template_id','refund_amt'] as $key) {
                if (property_exists($response,$key) && isset($request->data->{$key})) { $response->{$key}=$request->data->{$key}; }
            }
            return JsonUtil::encode((object)['data'=>$response,'sign'=>RsaUtil::sign(JsonUtil::encode($response),$platformPrivate)]);
        });
        $config=new ConfigUtil('DEMO-SYSTEM',$merchantPrivate,$platformPublic);
        return ['client'=>new SubscriptionClientUtil($config,$transport),'config'=>$config,'transport'=>$transport,
            'platformPrivate'=>$platformPrivate,'platformPublic'=>$platformPublic,'merchantPublic'=>$merchantPublic];
    }
    public static function invoke(SubscriptionClientUtil $client,string $slug,?array $override=null): \stdClass
    {
        $data=$override ?? get_object_vars(SampleDataUtil::make($slug,'request'));
        $sensitive=[];
        foreach (['cert_no_rsa','mobile_no_rsa','user_mobile_rsa','card_no_rsa'] as $name) {
            if (array_key_exists($name,$data)) { unset($data[$name]);$sensitive[$name]='SYNTHETIC-NOT-CUSTOMER'; }
        }
        $method=ContractUtil::get($slug)['method'];
        return match($slug) {
            'subscription-open'=>$client->{$method}($data,$sensitive),
            'sms-send-record'=>$client->{$method}($data,'MOCK-SENT-RECEIPT',$sensitive),
            default=>$client->{$method}($data),
        };
    }
}
