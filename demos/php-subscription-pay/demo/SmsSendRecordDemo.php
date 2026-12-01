<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\SmsSendRecordDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 短信发送日志上送：/kac-institutepay-ser/api/contract/sms/send/record
 * 离线运行：php demo/SmsSendRecordDemo.php --list
 * 选择场景：php demo/SmsSendRecordDemo.php --scenario first
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */

/** 首次扣费通知记录。
 * 商户短信供应商已经确认发送成功，才上送首次扣费通知记录。本接口不会替商户发送短信。
 */
function scenario_first(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-SMS-FIRST',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
        // 必填：实际短信发送成功时间；Demo按14位年月日时分秒处理，原文格式差异见README。
        'send_time' => '20261115120000',
        // 必填：1首次扣费通知，2扣费预通知；选择与已发送短信一致的类型。
        'sms_notification_type' => '1',
        // 必填：S表示短信已经发送成功；发送失败时不能用此接口假报成功。
        'status' => 'S',
        // 必填：实际发送的短信内容；包含商户名称及金额，具体文案按对接要求确认。
        'msg_body' => '演示商户：扣费通知，金额10.00元（离线文案）',
    ]);

    // 敏感明文独立提供，公共客户端会用平台公钥加密，不写入日志。
    $sensitiveData = $example->sensitive([
        // 必填敏感明文：短信实际接收号码；使用平台公钥加密，不发送明文。
        'user_mobile_rsa' => 'SYNTHETIC-MOBILE',
    ]);

    // 仅本地审计引用，不进入发给平台的data；live必须提供真实成功回执。
    $receiptId = $example->receipt('MOCK-SENT-FIRST');

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->recordSms($requestData, $receiptId, $sensitiveData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } else {
        $example->message = '短信日志已受理：保存本地发送回执和上送记录；真实短信由商户发送，日志不会触发扣款。';
    }
    return $response;
}

/** 扣费预通知记录。
 * 本期扣费预通知已经发送成功，保存真实发送回执再上送日志。日志不触发扣款，扣款遵循账单原计划。
 */
function scenario_reminder(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-SMS-REMINDER',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        'bill_no' => 'DEMO-BILL',
        // 必填：实际短信发送成功时间；Demo按14位年月日时分秒处理，原文格式差异见README。
        'send_time' => '20261115120000',
        // 必填：1首次扣费通知，2扣费预通知；选择与已发送短信一致的类型。
        'sms_notification_type' => '2',
        // 必填：S表示短信已经发送成功；发送失败时不能用此接口假报成功。
        'status' => 'S',
        // 必填：实际发送的短信内容；包含商户名称及金额，具体文案按对接要求确认。
        'msg_body' => '演示商户：扣费预通知，金额10.00元（离线文案）',
    ]);

    // 敏感明文独立提供，公共客户端会用平台公钥加密，不写入日志。
    $sensitiveData = $example->sensitive([
        // 必填敏感明文：短信实际接收号码；使用平台公钥加密，不发送明文。
        'user_mobile_rsa' => 'SYNTHETIC-MOBILE',
    ]);

    // 仅本地审计引用，不进入发给平台的data；live必须提供真实成功回执。
    $receiptId = $example->receipt('MOCK-SENT-REMINDER');

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->recordSms($requestData, $receiptId, $sensitiveData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } else {
        $example->message = '短信日志已受理：保存本地发送回执和上送记录；真实短信由商户发送，日志不会触发扣款。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'first' => '首次扣费通知记录',
            'reminder' => '扣费预通知记录',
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
            'first' => scenario_first($example),
            'reminder' => scenario_reminder($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
