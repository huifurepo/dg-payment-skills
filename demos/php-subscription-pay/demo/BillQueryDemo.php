<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\BillQueryDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;
use SubscriptionDemo\Util\DecimalNumberUtil;

/**
 * 账单查询：/kac-institutepay-ser/api/bill/query2
 * 离线运行：php demo/BillQueryDemo.php --list
 * 选择场景：php demo/BillQueryDemo.php --scenario waiting
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 待扣或部分扣款。
 * 账单尚未全额扣款。查看实际状态和金额，继续按账单查询，不把请求成功当作付款完成。
 */
function scenario_waiting(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-BILL-WAITING',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bill_no' => 'DEMO-BILL',
        'status' => 'PORTION_CHARGE',
        'bill_amt' => '10.00',
        'charge_amt' => '2.00',
        'wait_charge_amt' => '8.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryBill($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->status ?? null) === 'WAIT_CHARGE') {
        $example->message = '账单待扣款：按原账单计划处理，后续查询或等待代扣通知。';
    } elseif (($response->status ?? null) === 'PORTION_CHARGE') {
        $example->message = '账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。';
    } elseif (($response->status ?? null) === 'ALREADY_CHARGE') {
        $example->message = '账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。';
    } elseif (($response->status ?? null) === 'REFUND') {
        $example->message = '账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。';
    } else {
        $example->message = '账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。';
    }
    return $response;
}

/** 已扣款及裸数字金额。
 * 模拟 bill_amt 和 charge_amt 返回裸数字 0.01，wait_charge_amt 返回字符串 "0.00"，按原始类型验签。
 */
function scenario_paid(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-BILL-PAID',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bill_no' => 'DEMO-BILL',
        'status' => 'ALREADY_CHARGE',
        'bill_amt' => new DecimalNumberUtil("0.01"),
        'charge_amt' => new DecimalNumberUtil("0.01"),
        'wait_charge_amt' => "0.00",
        'knock_off_amt' => '0.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryBill($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->status ?? null) === 'WAIT_CHARGE') {
        $example->message = '账单待扣款：按原账单计划处理，后续查询或等待代扣通知。';
    } elseif (($response->status ?? null) === 'PORTION_CHARGE') {
        $example->message = '账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。';
    } elseif (($response->status ?? null) === 'ALREADY_CHARGE') {
        $example->message = '账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。';
    } elseif (($response->status ?? null) === 'REFUND') {
        $example->message = '账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。';
    } else {
        $example->message = '账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。';
    }
    return $response;
}

/** 已退款。
 * 账单显示已退款时，仍用原退款流水查具体退款记录；退款不会自动关闭整个订阅。
 */
function scenario_refunded(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-BILL-REFUNDED',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bill_no' => 'DEMO-BILL',
        'status' => 'REFUND',
        'bill_amt' => '10.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryBill($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->status ?? null) === 'WAIT_CHARGE') {
        $example->message = '账单待扣款：按原账单计划处理，后续查询或等待代扣通知。';
    } elseif (($response->status ?? null) === 'PORTION_CHARGE') {
        $example->message = '账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。';
    } elseif (($response->status ?? null) === 'ALREADY_CHARGE') {
        $example->message = '账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。';
    } elseif (($response->status ?? null) === 'REFUND') {
        $example->message = '账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。';
    } else {
        $example->message = '账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'waiting' => '待扣或部分扣款',
            'paid' => '已扣款及裸数字金额',
            'refunded' => '已退款',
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
            'waiting' => scenario_waiting($example),
            'paid' => scenario_paid($example),
            'refunded' => scenario_refunded($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
