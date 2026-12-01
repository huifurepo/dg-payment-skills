<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;
use SubscriptionDemo\Util\{JsonUtil,RsaUtil};
use SubscriptionDemo\Util\{ContractUtil,RequestValidatorUtil};
use SubscriptionDemo\Util\TransportUtil;

final class SubscriptionClientUtil
{
    public function __construct(private ConfigUtil $config, private TransportUtil $transport) {}

    public function openSubscription(array $data, array $sensitive = []): \stdClass
    {
        // PHP otherwise silently accepts extra positional arguments on user-defined methods.
        if (func_num_args()>2) { throw new \InvalidArgumentException('Only business data and sensitive fields are accepted'); }
        return $this->send('subscription-open', $data, $sensitive);
    }
    public function querySubscription(array $data): \stdClass { return $this->send('subscription-query', $data); }
    public function queryMultiperiod(array $data): \stdClass { return $this->send('multiperiod-query', $data); }
    public function queryBill(array $data): \stdClass { return $this->send('bill-query', $data); }
    public function stopSubscription(array $data): \stdClass { return $this->send('subscription-stop', $data); }
    public function stopBill(array $data): \stdClass { return $this->send('bill-stop', $data); }
    public function refund(array $data): \stdClass { return $this->send('refund', $data); }
    public function queryRefund(array $data): \stdClass { return $this->send('refund-query', $data); }
    /** Receipt is an application audit reference, never sent to KAC. */
    public function recordSms(array $data, string $successfulReceiptId, array $sensitive = []): \stdClass
    {
        if (trim($successfulReceiptId)==='') { throw new \InvalidArgumentException('Actual successful SMS receipt required'); }
        return $this->send('sms-send-record', $data, $sensitive);
    }

    private function send(string $slug, array $data, array $sensitive = []): \stdClass
    {
        $contract=ContractUtil::get($slug);
        $rsaFields=$slug === 'subscription-open' ? ['cert_no_rsa','mobile_no_rsa','card_no_rsa'] : ($slug === 'sms-send-record' ? ['user_mobile_rsa'] : []);
        foreach ($sensitive as $name=>$plain) {
            if (!in_array($name, $rsaFields, true) || array_key_exists($name, $data) || !is_string($plain)) { throw new \InvalidArgumentException('Invalid/conflicting sensitive field'); }
            $length=preg_match_all('/./us', $plain);
            if ($length===false || $length>64) { throw new \InvalidArgumentException('Sensitive plaintext encoding/length invalid'); }
            $data[$name]=RsaUtil::encrypt($plain, $this->config->SYS_PUB_KEY);
        }
        foreach ($rsaFields as $name) {
            if (isset($data[$name])) { RsaUtil::validateCiphertext($data[$name], $this->config->SYS_PUB_KEY); }
        }
        $object=(object)$data;
        RequestValidatorUtil::validate($slug, 'request', $object);
        $envelope=(object)['sys_id'=>$this->config->appId,'data'=>$object,'sign'=>RsaUtil::sign(JsonUtil::encode($object), $this->config->PRI_KEY)];
        if (strlen($envelope->sign)>512) { throw new \InvalidArgumentException('Signature exceeds documented envelope limit'); }
        if ($this->config->productId !== null) { $envelope->product_id=$this->config->productId; }
        $response=JsonUtil::decodeResponse($this->transport->post($contract['uri'], JsonUtil::encode($envelope), RequestHeaderUtil::forRequest($this->config->skillSource, $envelope->sys_id)));
        if (!$response instanceof \stdClass || !($response->data ?? null) instanceof \stdClass || !is_string($response->sign ?? null)) {
            throw new \UnexpectedValueException('Response envelope invalid');
        }
        if (!RsaUtil::verify(JsonUtil::encode($response->data), $response->sign, $this->config->SYS_PUB_KEY)) {
            throw new \UnexpectedValueException('Response signature invalid: SHA256WithRSA over canonical data; check platform public key/environment and unmodified response. Response is untrusted.');
        }
        return $response->data;
    }
}
