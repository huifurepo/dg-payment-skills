<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\RefundDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 退款：/kac-institutepay-ser/api/refund
 * 离线运行：php demo/RefundDemo.php --list
 * 选择场景：php demo/RefundDemo.php --scenario full
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */
// 可选custom_notify_url是交易异步地址；未知异步传输仍使用查询补偿，不能套用后台推送协议。

/** 全额退款。
 * 离线假设原账单已付10.00、尚未退款。真实退款额必须从本地已核实可退额度取得；保存本次退款定位信息。
 */
function scenario_full(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-REFUND-FULL',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
        // 必填：退款金额字符串，保留两位小数且大于0；真实值来自已核实的可退额度。
        'refund_amt' => '10.00',
        // 选填：便于对账的退款原因，不放证件号等个人资料。
        'remark' => '演示：退还已核实可退余额',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'trans_stat' => 'S',
        'refund_amt' => '10.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->refund($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->trans_stat ?? null) === 'S') {
        $example->message = '该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。';
    } elseif (($response->trans_stat ?? null) === 'P') {
        $example->message = '退款仍在处理中：保存原退款定位流水，使用queryRefund查询；不重复申请。';
    } elseif (($response->trans_stat ?? null) === 'F') {
        $example->message = '该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。';
    } else {
        $example->message = '退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。';
    }
    return $response;
}

/** 部分退款。
 * 离线演示从10.00已付账单中退2.00；后续仍需按原支付累计退款，不因本次金额较小而跳过业务额度检查。
 */
function scenario_partial(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-REFUND-PARTIAL',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
        // 必填：退款金额字符串，保留两位小数且大于0；真实值来自已核实的可退额度。
        'refund_amt' => '2.00',
        // 选填：便于对账的退款原因，不放证件号等个人资料。
        'remark' => '演示：部分退款',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'trans_stat' => 'S',
        'refund_amt' => '2.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->refund($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->trans_stat ?? null) === 'S') {
        $example->message = '该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。';
    } elseif (($response->trans_stat ?? null) === 'P') {
        $example->message = '退款仍在处理中：保存原退款定位流水，使用queryRefund查询；不重复申请。';
    } elseif (($response->trans_stat ?? null) === 'F') {
        $example->message = '该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。';
    } else {
        $example->message = '退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。';
    }
    return $response;
}

/** 退款处理中。
 * 平台受理但尚未完成。不要再发一笔新退款；使用已保存的原退款流水调用退款查询。
 */
function scenario_pending(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-REFUND-PENDING',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
        // 必填：退款金额字符串，保留两位小数且大于0；真实值来自已核实的可退额度。
        'refund_amt' => '2.00',
        // 选填：便于对账的退款原因，不放证件号等个人资料。
        'remark' => '演示：处理中',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'trans_stat' => 'P',
        'refund_amt' => '2.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->refund($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->trans_stat ?? null) === 'S') {
        $example->message = '该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。';
    } elseif (($response->trans_stat ?? null) === 'P') {
        $example->message = '退款仍在处理中：保存原退款定位流水，使用queryRefund查询；不重复申请。';
    } elseif (($response->trans_stat ?? null) === 'F') {
        $example->message = '该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。';
    } else {
        $example->message = '退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'full' => '全额退款',
            'partial' => '部分退款',
            'pending' => '退款处理中',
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
            'full' => scenario_full($example),
            'partial' => scenario_partial($example),
            'pending' => scenario_pending($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
