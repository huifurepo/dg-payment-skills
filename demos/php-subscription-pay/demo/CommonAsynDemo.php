<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\CommonAsynDemo;
require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\AsynNotifyUtil;

/** 参考原包CommonAsynResultController：框架将表单参数传入本函数。 */
function processAsynResult(array $form, callable $business): string
{
    // 表单由框架解码一次；不可再次urldecode。业务方法的参数是已验签通知对象。
    if (!is_string($form['resp_data'] ?? null) || !is_string($form['sign'] ?? null)) {
        throw new \InvalidArgumentException('Expected resp_data and sign form strings');
    }
    $projectNo = getenv('projectNo');
    $huifuId = getenv('huifuId');
    return AsynNotifyUtil::handle($form['resp_data'], $form['sign'], getenv('SYS_PUB_KEY') ?: '',
        $business, $projectNo === false ? '' : $projectNo, $huifuId === false ? '' : $huifuId);
}

// 在项目控制器中调用 processAsynResult($_POST, $yourBusinessHandler)。
// 成功：HTTP200返回得到的ACK；验签/业务失败：捕获异常，返回非200，不输出成功ACK。
// yourBusinessHandler按msg_type分派；五个*AsynDemo.php说明各类型的业务注意点。
// 此处不提供默认返回true的真实处理器，也不把前端回跳或交易异步当成后台推送。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    echo "此文件供项目控制器调用processAsynResult；离线运行例如：php demo/BindCardAsynDemo.php\n";
}
