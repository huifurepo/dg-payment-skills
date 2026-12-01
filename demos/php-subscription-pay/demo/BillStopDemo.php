<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\BillStopDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 账单终止：/kac-institutepay-ser/api/bill/stop
 * 离线运行：php demo/BillStopDemo.php --list
 * 选择场景：php demo/BillStopDemo.php --scenario stop
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 终止指定一期。
 * 业务确认只终止指定一期。已支付账单应走退款，不能以终止代替退款；其他期次与合同需分别处理。
 */
function scenario_stop(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-STOPBILL-STOP',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bill_no' => 'DEMO-BILL',
        'status' => 'STOP'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->stopBill($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->status ?? null) === 'STOP') {
        $example->message = '该期账单已终止：仅处理这个bill_no；其他账单和合同状态分别确认。';
    } else {
        $example->message = '终止结果待确认：使用queryBill查原账单；已支付账单另走退款。';
    }
    return $response;
}

/** 终止超时后查询。
 * 保存前次终止的账单号，此处仅查账单；查询返回STOP才按实际业务确认已终止。
 */
function scenario_after_timeout(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-STOPBILL-AFTER-TIMEOUT',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bill_no' => 'DEMO-BILL',
        'status' => 'STOP'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryBill($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->status ?? null) === 'STOP') {
        $example->message = '该期账单已终止：仅处理这个bill_no；其他账单和合同状态分别确认。';
    } else {
        $example->message = '终止结果待确认：使用queryBill查原账单；已支付账单另走退款。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'stop' => '终止指定一期',
            'after-timeout' => '终止超时后查询',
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
