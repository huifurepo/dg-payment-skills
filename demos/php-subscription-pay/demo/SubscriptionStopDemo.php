<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\SubscriptionStopDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 关闭订阅：/kac-institutepay-ser/api/multiperiod/stop
 * 离线运行：php demo/SubscriptionStopDemo.php --list
 * 选择场景：php demo/SubscriptionStopDemo.php --scenario stop
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 主动解约。
 * 用户明确要求关闭合同，使用原合同号。请求受理后可查询合同状态；已付账单需要退款时另走退款接口。
 */
function scenario_stop(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-STOPSUB-STOP',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no' => 'DEMO-CONTRACT',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_no' => 'DEMO-CONTRACT'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->stopSubscription($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } else {
        $example->message = '关闭请求已受理：使用queryMultiperiod查原合同确认状态；不要自动退款或重发。';
    }
    return $response;
}

/** 停止请求超时后查询。
 * 前次关闭请求结果未知，此处仅查询原合同状态，不重复发送停止请求。
 */
function scenario_after_timeout(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-STOPSUB-AFTER-TIMEOUT',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no' => 'DEMO-CONTRACT',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_status' => 'STOP'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryMultiperiod($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->multi_period_status ?? null) === 'STOP') {
        $example->message = '原合同已显示STOP：按实际合同状态处理后续业务；已支付账单仍单独处理退款。';
    } else {
        $example->message = '尚未确认合同已停止：保存实际返回，继续按原合同查询；不自动重发关闭请求。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'stop' => '主动解约',
            'after-timeout' => '停止请求超时后查询',
        ];
        $options = DemoUtil::options(array_slice($argv, 1), $scenarios);
        if ($options['list']) {
            foreach ($scenarios as $name => $description) {
                echo $name.'：'.$description.PHP_EOL;
            }
            exit(0);
        }
        $example = DemoUtil::fromOptions($options);
        $response = match ($options['scenario']) {
            'stop' => scenario_stop($example),
            'after-timeout' => scenario_after_timeout($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
