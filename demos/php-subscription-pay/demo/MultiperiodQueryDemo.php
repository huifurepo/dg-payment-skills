<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\MultiperiodQueryDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 多期账单查询：/kac-institutepay-ser/api/multiperiod/query
 * 离线运行：php demo/MultiperiodQueryDemo.php --list
 * 选择场景：php demo/MultiperiodQueryDemo.php --scenario details
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 读取各期账单。
 * 已取得合同号，读取账单明细；保存每期bill_no供短信日志、查账单及退款使用。
 */
function scenario_details(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-MULTI-DETAILS',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no' => 'DEMO-CONTRACT',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_status' => 'PROCESS',
        'multi_period_info_details' => [(object)[
            'bill_no' => 'DEMO-BILL',
            'bill_amt' => '10.00'
        ]]
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryMultiperiod($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (is_array($response->multi_period_info_details ?? null) && count($response->multi_period_info_details) > 0) {
        $billNumbers = [];
        foreach ($response->multi_period_info_details as $detail) {
            // 只读取可用项；其他项仍保留在原响应，不抛字段表校验错误。
            if ($detail instanceof \stdClass && is_string($detail->bill_no ?? null)) {
                $billNumbers[] = $detail->bill_no;
            }
        }
        $example->message = '已取得账单列表：逐项读取实际bill_no；缺字段的项保留待核对，不编造账单。';
        $example->message .= " 可读取的账单号数量：".count($billNumbers);
    } else {
        $example->message = '没有可用账单列表：等待出账通知或按原合同查询，不猜测账单号。';
    }
    return $response;
}

/** 暂未取得明细。
 * 本地模拟尚无明细。不要根据模板或金额自行生成平台账单号；后续按合同查询或等待出账通知。
 */
function scenario_empty(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-MULTI-EMPTY',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        'multi_period_no' => 'DEMO-CONTRACT',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_info_details' => []
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryMultiperiod($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (is_array($response->multi_period_info_details ?? null) && count($response->multi_period_info_details) > 0) {
        $billNumbers = [];
        foreach ($response->multi_period_info_details as $detail) {
            // 只读取可用项；其他项仍保留在原响应，不抛字段表校验错误。
            if ($detail instanceof \stdClass && is_string($detail->bill_no ?? null)) {
                $billNumbers[] = $detail->bill_no;
            }
        }
        $example->message = '已取得账单列表：逐项读取实际bill_no；缺字段的项保留待核对，不编造账单。';
        $example->message .= " 可读取的账单号数量：".count($billNumbers);
    } else {
        $example->message = '没有可用账单列表：等待出账通知或按原合同查询，不猜测账单号。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'details' => '读取各期账单',
            'empty' => '暂未取得明细',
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
            'details' => scenario_details($example),
            'empty' => scenario_empty($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
