<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

use SubscriptionDemo\Util\{ConfigUtil, SubscriptionClientUtil};
use SubscriptionDemo\Util\{JsonUtil, RsaUtil};
use SubscriptionDemo\Util\{HttpUtil, MockTransportUtil, TransportUtil};

/** 示例公共设施：配置、离线签名响应和输出。业务参数与状态分支在接口文件里。 */
final class DemoUtil
{
    public SubscriptionClientUtil $client;
    public ?MockTransportUtil $mock = null;
    public string $platformPrivate = '';
    public string $platformPublic = '';
    public string $message = '';
    public ?\stdClass $responseOverride = null;
    public bool $invalidSignature = false;
    private ?\stdClass $response = null;
    public readonly bool $live;
    public readonly ConfigUtil $config;

    /** 仅生成离线演示密钥，不保存到磁盘，也不读取真实凭据。 */
    public static function temporaryKeys(): array
    {
        $key = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
        if (!$key || !openssl_pkey_export($key, $private)) {
            throw new \RuntimeException('Mock key generation failed');
        }
        return [$private, openssl_pkey_get_details($key)['key']];
    }

    public function __construct(
        private ?array $actualRequest = null,
        ?ConfigUtil $config = null,
        ?TransportUtil $transport = null
    ) {
        $this->live = $config !== null;
        if ($this->live && $actualRequest === null) {
            throw new \InvalidArgumentException('Live requires explicit request data');
        }
        if ($actualRequest !== null) {
            $allowed = ['data', 'sensitive', 'successful_receipt_id'];
            if (array_diff(array_keys($actualRequest), $allowed) || !is_array($actualRequest['data'] ?? null)) {
                throw new \InvalidArgumentException('Request file requires data and known keys');
            }
            if (isset($actualRequest['sensitive']) && !is_array($actualRequest['sensitive'])) {
                throw new \InvalidArgumentException('Sensitive input requires an object');
            }
            if (isset($actualRequest['successful_receipt_id']) && !is_string($actualRequest['successful_receipt_id'])) {
                throw new \InvalidArgumentException('Receipt requires a string');
            }
        }
        if ($config === null) {
            [$merchantPrivate, $merchantPublic] = self::temporaryKeys();
            [$this->platformPrivate, $this->platformPublic] = self::temporaryKeys();
            $config = new ConfigUtil('DEMO-SYSTEM', $merchantPrivate, $this->platformPublic);
            $this->mock = new MockTransportUtil(function (string $path, string $body) use ($merchantPublic): string {
                $envelope = JsonUtil::decode($body);
                if (!RsaUtil::verify(JsonUtil::encode($envelope->data), $envelope->sign, $merchantPublic)) {
                    throw new \RuntimeException('Mock request signature invalid');
                }
                $data = $this->responseOverride ?? $this->response;
                if ($data === null) {
                    throw new \LogicException('Scenario must provide an explicit mock response');
                }
                $signature = RsaUtil::sign(JsonUtil::encode($data), $this->platformPrivate);
                if ($this->invalidSignature) {
                    $signature = base64_encode(str_repeat('x', 256));
                }
                return JsonUtil::encode((object)['data' => $data, 'sign' => $signature]);
            });
            $transport = $transport ?? $this->mock;
        }
        $this->config = $config;
        $this->client = new SubscriptionClientUtil($config, $transport ?? new HttpUtil($config->baseUrl()));
    }

    public function business(array $offlineData): array
    {
        if ($this->actualRequest === null) {
            return $offlineData;
        }
        $data = $this->actualRequest['data'];
        // 只允许原配置中的真实项目/模板作为默认值，不补离线样例字段。
        foreach (['project_no' => 'projectNo', 'template_id' => 'templateId'] as $field => $property) {
            if (array_key_exists($field, $offlineData) && !array_key_exists($field, $data) && $this->config->{$property} !== '') {
                $data[$field] = $this->config->{$property};
            }
        }
        return $data;
    }

    public function sensitive(array $offlineData): array
    {
        return $this->actualRequest !== null ? ($this->actualRequest['sensitive'] ?? []) : $offlineData;
    }

    public function receipt(string $offlineReceipt): string
    {
        return $this->actualRequest !== null ? ($this->actualRequest['successful_receipt_id'] ?? '') : $offlineReceipt;
    }

    public function reply(\stdClass $offlineResponse): void
    {
        // live 的响应只能来自平台；此值仅供离线传输器使用。
        $this->response = $offlineResponse;
    }

    /** 只脱敏用于展示的副本，函数返回的原响应不修改。未知字段默认隐藏。 */
    public static function redact(mixed $value): mixed
    {
        if (is_array($value)) {
            return array_map(self::redact(...), $value);
        }
        if (!$value instanceof \stdClass) {
            return $value;
        }
        $visible = ['resp_code','status','trans_stat','bind_status','multi_period_status','bill_no',
            'multi_period_no','project_no','req_seq_id','req_date','refund_seq_id','bill_amt','charge_amt',
            'wait_charge_amt','knock_off_amt','refund_amt','multi_period_info_details','bill_infos',
            'bill_status','pay_status','pay_amt','ord_amt','msg_type'];
        $copy = new \stdClass();
        foreach (get_object_vars($value) as $key => $item) {
            $copy->{$key} = in_array($key, $visible, true) ? self::redact($item) : '[已隐藏；原值保留在response变量中]';
        }
        return $copy;
    }

    public function display(\stdClass $response): void
    {
        echo '模式：'.($this->live ? 'live' : 'mock（临时密钥，本地模拟）').PHP_EOL;
        echo '签验：已通过；仍需按业务状态判断结果'.PHP_EOL;
        echo '下一步：'.$this->message.PHP_EOL;
        echo '返回数据（脱敏展示，金额不经浮点转换）：'.PHP_EOL;
        foreach (get_object_vars(self::redact($response)) as $name => $value) {
            echo '  '.$name.': '.JsonUtil::encode($value).PHP_EOL;
        }
    }

    /** --list 在初始化密钥前返回；默认一次只运行一个场景。 */
    public static function options(array $arguments, array $scenarios): array
    {
        $options = ['scenario' => array_key_first($scenarios), 'request' => null, 'list' => false, 'live' => false];
        for ($index = 0; $index < count($arguments); $index++) {
            $argument = $arguments[$index];
            if ($argument === '--list' || $argument === '--help') {
                $options['list'] = true;
            } elseif ($argument === '--live') {
                $options['live'] = true;
            } elseif (in_array($argument, ['--scenario', '--request'], true)) {
                if (!isset($arguments[++$index])) {
                    throw new \InvalidArgumentException('Missing option value');
                }
                $options[substr($argument, 2)] = $arguments[$index];

            } else {
                throw new \InvalidArgumentException('Unknown example option');
            }
        }
        if (!array_key_exists($options['scenario'], $scenarios)) {
            throw new \InvalidArgumentException('Unknown scenario; use --list');
        }
        return $options;
    }

    public static function fromOptions(array $options): self
    {
        if (!$options['live']) {
            if ($options['request'] !== null) {
                throw new \InvalidArgumentException('Request file requires --live');
            }
            return new self();
        }
        if ($options['request'] === null || !is_readable($options['request'])) {
            throw new \InvalidArgumentException('Live requires --request readable.json');
        }
        $request = json_decode(file_get_contents($options['request']), true, 512, JSON_THROW_ON_ERROR);
        if (!is_array($request)) {
            throw new \InvalidArgumentException('Request file requires an object');
        }
        return new self($request, ConfigUtil::fromEnv());
    }

    public static function failure(\Throwable $error): string
    {
        // 不直接回显异常原文，其中可能带本地路径或客户输入。
        $message = $error->getMessage();
        if (str_starts_with($message, 'Business processing incomplete')) {
            return '业务处理未完成：本次不返回成功ACK，请检查接入的业务处理函数。';
        }
        if (str_starts_with($message, 'Notification CLI is offline')) {
            return '通知场景仅供离线演示；真实平台表单请交给 CommonAsynDemo 的业务适配函数。';
        }
        if (preg_match('/^(Missing |Expected string: |Length invalid: |Invalid calendar value: |Invalid decimal amount: )([a-z_]+)$/D', $message, $match)) {
            return '请求参数有误：检查字段 '.$match[2].' 的必填、字符串类型、长度及格式。';
        }
        if (stripos($message, 'signature') !== false) {
            return '签验失败：检查平台公钥与网关环境，不处理为成功，也不跳过验签。';
        }
        if (str_contains($message, 'scenario') || str_contains($message, 'option')) {
            return '场景参数有误：使用 --list 查看场景，--scenario 后填写一个场景标识。';
        }
        if ($error instanceof \InvalidArgumentException || str_contains($message, 'key file')) {
            return '配置或请求参数有误：检查字段说明、--live、--request、原名密钥配置和host；真实调用不会补用演示参数。';
        }
        return '网络、HTTP或本地处理未得到可信结果：保留原单标识，使用本接口文件说明的查询方法补偿，不自动重发资金请求。';
    }
}
