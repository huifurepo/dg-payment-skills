<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\SubscriptionQueryDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 用户订阅查询：/kac-institutepay-ser/api/subscription/query
 * 离线运行：php demo/SubscriptionQueryDemo.php --list
 * 选择场景：php demo/SubscriptionQueryDemo.php --scenario bound
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 已绑卡。
 * 按已保存的原开通流水查询，演示绑卡成功。绑卡成功仍不等于某一期付款成功。
 */
function scenario_bound(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-SUBQUERY-BOUND',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        'org_req_seq_id' => 'DEMO-OPEN-001',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bind_status' => 'S',
        'multi_period_no' => 'DEMO-CONTRACT'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->querySubscription($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->bind_status ?? null) === 'S') {
        $example->message = '已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。';
    } elseif (($response->bind_status ?? null) === '') {
        $example->message = '尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。';
    } else {
        $example->message = '绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。';
    }
    return $response;
}

/** 尚未绑卡。
 * 用户尚未完成授权，演示文档允许的空绑卡状态。缺失状态只提示待确认，不据此抛字段校验错误。
 */
function scenario_unbound(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-SUBQUERY-UNBOUND',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        'org_req_seq_id' => 'DEMO-OPEN-001',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bind_status' => ''
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->querySubscription($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->bind_status ?? null) === 'S') {
        $example->message = '已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。';
    } elseif (($response->bind_status ?? null) === '') {
        $example->message = '尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。';
    } else {
        $example->message = '绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。';
    }
    return $response;
}

/** 开通超时后查询。
 * 原开通请求超时但结果未知；本场景只查保存的原流水，不重新开通，也不替换原业务单。
 */
function scenario_after_timeout(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-SUBQUERY-AFTER-TIMEOUT',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        'org_req_seq_id' => 'DEMO-OPEN-UNKNOWN',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'bind_status' => 'S',
        'multi_period_no' => 'DEMO-CONTRACT'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->querySubscription($requestData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (($response->bind_status ?? null) === 'S') {
        $example->message = '已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。';
    } elseif (($response->bind_status ?? null) === '') {
        $example->message = '尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。';
    } else {
        $example->message = '绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'bound' => '已绑卡',
            'unbound' => '尚未绑卡',
            'after-timeout' => '开通超时后查询',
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
            'bound' => scenario_bound($example),
            'unbound' => scenario_unbound($example),
            'after-timeout' => scenario_after_timeout($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
