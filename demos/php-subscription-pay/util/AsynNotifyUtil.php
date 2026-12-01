<?php
declare(strict_types=1);
namespace SubscriptionDemo\Util;

/** 只负责通知验签和应答时序；业务处理由调用方传入，不创建存储层。 */
final class AsynNotifyUtil
{
    public static function handle(string $raw, string $sign, string $publicKey, callable $business,
        string $projectNo = '', string $huifuId = ''): string
    {
        // raw 必须是框架表单解码一次得到的 resp_data；不能再次URL解码或重新编码。
        if (strlen($raw) > 1048576 || !RsaUtil::verify($raw, $sign, $publicKey)) {
            throw new \InvalidArgumentException('Notification signature invalid');
        }
        $data = JsonUtil::decodeResponse($raw);
        if (!$data instanceof \stdClass || !in_array($data->msg_type ?? null,
            ['BindCard', 'BillRelease', 'AutomaticDeduction', 'InPreRefund', 'IcsAutoRefund'], true)) {
            throw new \InvalidArgumentException('Unknown notification type');
        }
        if (($projectNo !== '' && property_exists($data, 'project_no') && $data->project_no !== $projectNo)
            || ($huifuId !== '' && property_exists($data, 'huifu_id') && $data->huifu_id !== $huifuId)) {
            throw new \InvalidArgumentException('Notification identity mismatch');
        }
        // 不按字段表校验返回。调用方负责原单、身份、金额与幂等，并在可靠处理后返回true。
        // 未接入业务、处理失败或抛异常，均不能返回成功ACK。
        if ($business($data) !== true) {
            throw new \RuntimeException('Business processing incomplete; do not ACK');
        }
        // 稳定ACK不是去重实现；重复通知仍须由调用方的业务方法幂等处理。
        return 'RECV_ORD_ID_'.hash('sha256', $raw);
    }
}
