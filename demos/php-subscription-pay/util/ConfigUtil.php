<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

/** 名称沿用原 Java RsaSecretKeyConstant；appId 对应报文 sys_id。 */
final readonly class ConfigUtil
{
    public string $skillSource;
    public function __construct(
        public string $appId,
        public string $PRI_KEY,
        public string $SYS_PUB_KEY,
        public ?string $productId = null,
        ?string $skillSource = null,
        public string $projectNo = '',
        public string $templateId = '',
        public string $huifuId = '',
        public string $host = 'kac.cloudpnr.com'
    ) {
        RequestHeaderUtil::validateSysId($appId);
        if ($productId !== null && ($productId === '' || strlen($productId) > 32)) {
            throw new \InvalidArgumentException('Invalid product ID');
        }
        RsaUtil::validateCredentials($PRI_KEY, $SYS_PUB_KEY);
        $this->skillSource = RequestHeaderUtil::resolve($skillSource);
    }

    /** 由显式 --live 调用；不加载 .env 文件，也不内置任何实际凭据。 */
    public static function fromEnv(): self
    {
        return new self(
            self::environment('appId'), self::environment('PRI_KEY'), self::environment('SYS_PUB_KEY'),
            projectNo: self::environment('projectNo'), templateId: self::environment('templateId'),
            huifuId: self::environment('huifuId'), host: self::environment('host', 'kac.cloudpnr.com')
        );
    }

    private static function environment(string $name, string $default = ''): string
    {
        $value = getenv($name);
        return $value === false || $value === '' ? $default : $value;
    }

    public function baseUrl(): string
    {
        // 原包 host 是主机名而非完整URL；只能通过HTTPS访问。
        if (!preg_match('/^[a-zA-Z0-9.-]+(?::[0-9]+)?$/D', $this->host)) {
            throw new \InvalidArgumentException('host must be a hostname, optionally with port');
        }
        return 'https://'.$this->host;
    }
}
