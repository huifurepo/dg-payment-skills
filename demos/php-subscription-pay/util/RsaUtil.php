<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

final class RsaUtil
{
    public static function validateCredentials(string $private, string $platformPublic): void
    {
        self::key($private, true);
        self::key($platformPublic, false);
    }
    private static function key(string $input, bool $private): \OpenSSLAsymmetricKey
    {
        if (!str_contains($input, '-----BEGIN')) {
            $type = $private ? 'PRIVATE KEY' : 'PUBLIC KEY';
            $der = base64_decode(preg_replace('/\s/', '', $input), true);
            if ($der === false || $der === '') { throw new \InvalidArgumentException('Invalid key encoding'); }
            $input = "-----BEGIN $type-----\n" . chunk_split(base64_encode($der), 64, "\n") . "-----END $type-----\n";
        }
        $key = $private ? openssl_pkey_get_private($input) : openssl_pkey_get_public($input);
        if (!$key || openssl_pkey_get_details($key)['type'] !== OPENSSL_KEYTYPE_RSA) {
            throw new \InvalidArgumentException('Invalid RSA key');
        }
        return $key;
    }

    public static function sign(string $data, string $private): string
    {
        if (!openssl_sign($data, $signature, self::key($private, true), OPENSSL_ALGO_SHA256)) {
            throw new \RuntimeException('RSA signing failed');
        }
        return base64_encode($signature);
    }

    public static function verify(string $data, string $signature, string $public): bool
    {
        $bytes = base64_decode($signature, true);
        return $bytes !== false && $bytes !== '' && openssl_verify($data, $bytes, self::key($public, false), OPENSSL_ALGO_SHA256) === 1;
    }

    public static function encrypt(string $plain, string $public): string
    {
        $key = self::key($public, false);
        if ($plain === '' || strlen($plain) > intdiv(openssl_pkey_get_details($key)['bits'], 8)-11) {
            throw new \InvalidArgumentException('RSA plaintext length invalid');
        }
        if (!openssl_public_encrypt($plain, $encrypted, $key, OPENSSL_PKCS1_PADDING)) {
            throw new \RuntimeException('RSA encryption failed');
        }
        return base64_encode($encrypted);
    }

    public static function validateCiphertext(string $ciphertext, string $public): void
    {
        $decoded = base64_decode($ciphertext, true);
        if ($decoded === false || strlen($decoded) !== intdiv(openssl_pkey_get_details(self::key($public, false))['bits'], 8)) {
            throw new \InvalidArgumentException('Expected RSA ciphertext, not plaintext');
        }
    }
}
