<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\RefundAsynDemo;
require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\{DemoUtil, JsonUtil, RsaUtil, AsynNotifyUtil};

/** 普通退款通知（InPreRefund）。运行：php demo/RefundAsynDemo.php --list
 * org_hf_seq_id关联原支付，hf_seq_id定位这笔退款。pay_amt为退款额；bill_infos.bill_amt是原账单额，不能当退款分摊。
 * 所有通知共用平台后台推送协议；本文件没有创建一个新的平台URL。
 */
function receive(string $respData, string $sign, string $publicKey, callable $business,
    string $projectNo = '', string $huifuId = ''): string
{
    // 第1步：验平台原文签名；不要把resp_data再次URL解码或重新JSON编码。
    return AsynNotifyUtil::handle($respData, $sign, $publicKey,
        static function (\stdClass $data) use ($business): bool {
            if ($data->msg_type !== 'InPreRefund') {
                throw new \InvalidArgumentException('Notification delivered to wrong handler');
            }
            // 第2步：接入项目的业务方法。核对身份/原单/金额、幂等处理后返回true。
            // 未接业务或处理失败要返回false/抛异常；不要把验签成功直接当成入账成功。
            return $business($data) === true;
        }, $projectNo, $huifuId);
    // 第3步：仅可靠处理成功才得到ACK；框架再返回HTTP200及该字符串。
}

function runScenario(string $scenario): string
{
    if (!in_array($scenario, ['success', 'business-failed', 'invalid-signature'], true)) {
        throw new \InvalidArgumentException('Unknown scenario');
    }
    // 下方只是离线模拟平台，真实通知不用商户来签名；不保存任何业务记录。
    [$privateKey, $publicKey] = DemoUtil::temporaryKeys();
    $notification = (object) [
        'msg_type' => 'InPreRefund',
        'project_no' => 'DEMO-PROJECT',
        'user_no' => 'DEMO-USER',
        'org_hf_seq_id' => 'DEMO-PAYMENT',
        'hf_seq_id' => 'DEMO-REFUND',
        'pay_amt' => '2.00',
        'pay_status' => 'S',
        'bill_infos' => [(object) [
            'bill_no' => 'DEMO-BILL',
            'multi_period_no' => 'DEMO-CONTRACT',
            'bill_amt' => '10.00'
        ]]
    ];
    $raw = JsonUtil::encode($notification);
    $sign = RsaUtil::sign($raw, $privateKey);
    if ($scenario === 'invalid-signature') { $sign = 'eA=='; }
    // success：模拟项目业务方法已处理；business-failed：模拟业务失败，不能ACK。
    return receive($raw, $sign, $publicKey,
        static fn(\stdClass $data): bool => $scenario !== 'business-failed');
}

if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $options = DemoUtil::options(array_slice($argv, 1), [
            'success' => '验签后业务处理成功',
            'business-failed' => '模拟业务失败，不返回ACK',
            'invalid-signature' => '模拟错误签名，不进入业务处理',
        ]);
        if ($options['list']) {
            echo "success：业务成功\nbusiness-failed：业务失败不ACK\ninvalid-signature：验签失败不ACK\n";
            exit(0);
        }
        if ($options['live'] || $options['request'] !== null) {
            throw new \InvalidArgumentException('Notification CLI is offline; integrate receive into your callback');
        }
        echo runScenario($options['scenario'])."\n";
        echo "这是离线应答演示；真实项目请向receive传入实际业务处理方法。\n";
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error)."\n");
        exit(1);
    }
}
