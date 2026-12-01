<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\RefundQueryDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 退款查询：/kac-institutepay-ser/api/refund/query
 * 离线运行：php demo/RefundQueryDemo.php --list
 * 选择场景：php demo/RefundQueryDemo.php --scenario success
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 退款成功。
 * 使用原退款记录中的定位流水查询，只有实际业务状态S表示该笔退款成功。
 */
function scenario_success(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-REFQUERY-SUCCESS',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        'refund_seq_id' => 'DEMO-REFUND',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'trans_stat' => 'S',
        'refund_amt' => '2.00'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryRefund($requestData);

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
 * 仍在处理中时继续按原单查询或等待可信通知，不更换退款流水重新申请。
 */
function scenario_pending(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-REFQUERY-PENDING',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        'refund_seq_id' => 'DEMO-REFUND',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'trans_stat' => 'P'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryRefund($requestData);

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

/** 退款失败。
 * 查询接口本身成功，查询到的退款却失败；按原记录排查原因，不将resp_code成功映射为退款成功。
 */
function scenario_failed(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-REFQUERY-FAILED',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        'refund_seq_id' => 'DEMO-REFUND',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'trans_stat' => 'F'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->queryRefund($requestData);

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
            'success' => '退款成功',
            'pending' => '退款处理中',
            'failed' => '退款失败',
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
            'success' => scenario_success($example),
            'pending' => scenario_pending($example),
            'failed' => scenario_failed($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
