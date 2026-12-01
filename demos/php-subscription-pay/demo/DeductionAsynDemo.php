<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\DeductionAsynDemo;
require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\{DemoUtil, JsonUtil, RsaUtil, AsynNotifyUtil};

/** 自动代扣通知（AutomaticDeduction）。运行：php demo/DeductionAsynDemo.php --list
 * pay_status=S成功、F失败。按原支付尝试流水关联，不能只按账单号永久去重；成功金额和原单核对后处理。
 * 所有通知共用平台后台推送协议；本文件没有创建一个新的平台URL。
 */
function receive(string $respData, string $sign, string $publicKey, callable $business,
    string $projectNo = '', string $huifuId = ''): string
{
    // 第1步：验平台原文签名；不要把resp_data再次URL解码或重新JSON编码。
    return AsynNotifyUtil::handle($respData, $sign, $publicKey,
        static function (\stdClass $data) use ($business): bool {
            if ($data->msg_type !== 'AutomaticDeduction') {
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
        'msg_type' => 'AutomaticDeduction',
        'project_no' => 'DEMO-PROJECT',
        'multi_period_no' => 'DEMO-CONTRACT',
        'user_no' => 'DEMO-USER',
        'bill_no' => 'DEMO-BILL',
        'hf_seq_id' => 'DEMO-PAYMENT',
        'pay_amt' => '10.00',
        'pay_status' => 'S'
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
