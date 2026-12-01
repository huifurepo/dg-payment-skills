<?php
declare(strict_types=1);
namespace SubscriptionDemo\Demo\SubscriptionOpenDemo;

require_once __DIR__.'/../util/BootstrapUtil.php';
use SubscriptionDemo\Util\DemoUtil;

/**
 * 开通用户订阅：/kac-institutepay-ser/api/subscription/open
 * 离线运行：php demo/SubscriptionOpenDemo.php --list
 * 选择场景：php demo/SubscriptionOpenDemo.php --scenario card
 * 真实调用：配置原包同名变量，追加 --live 和 --request /私有目录/request.json。
 * 文件含data业务对象，按需要带sensitive和successful_receipt_id；全部真实值由调用方提供。
 * 下方样例值仅mock使用；live不会补用样例值，场景名不会改变平台真实结果。
 * 两个请求头、请求校验、加密和签验由公共客户端完成；本文件展示具体业务步骤。
 */
// 其他选填项：multi_period_name自定义名称；multi_period_no自定义唯一合同号。
// bill_nos为分号分隔的唯一账单号，数量须与已有模板相符，总长度不超过2000字符。
// custom_notify_url是独立交易异步地址；后台推送地址需另外配置。
// deduction_first_force仅传Y才绑卡即扣，依项目短信时序和0–6点限制确认；默认不启用。
// 已有密文可放data的*_rsa；同一字段不能再出现在sensitive中。

/** 卡号绑卡。
 * 已取得用户授权和项目配置，使用卡号绑卡。先准备已有模板；返回授权链接后仍需用户完成页面授权。
 */
function scenario_card(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-OPEN-CARD',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        'project_no' => 'DEMO-PROJECT',
        // 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        'template_id' => 'DEMO-TEMPLATE',
        // 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        'bind_card_method' => '1',
        // 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        'card_name' => '离线演示用户',
        // 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        'bank_id' => '00000000',
        // 选填：D为借记卡；按实际卡类型选择C/D/S。
        'dc_type' => 'D',
        // 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        'page_ret_url' => 'https://example.invalid/return',
    ]);

    // 敏感明文独立提供，公共客户端会用平台公钥加密，不写入日志。
    $sensitiveData = $example->sensitive([
        // 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        'cert_no_rsa' => 'SYNTHETIC-ID',
        // 必填敏感明文：手机号；不要同时在data中再传同名密文。
        'mobile_no_rsa' => 'SYNTHETIC-MOBILE',
        // 卡号绑卡时必填：银行卡明文，由客户端加密；一键绑卡场景不默认填此字段。
        'card_no_rsa' => 'SYNTHETIC-CARD',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_no' => 'DEMO-CONTRACT',
        'user_no' => 'DEMO-USER',
        'agreement_url' => 'https://example.invalid/authorize?token=synthetic',
        'auth_token' => 'DEMO-AUTH-TOKEN'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->openSubscription($requestData, $sensitiveData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (is_string($response->agreement_url ?? null) && $response->agreement_url !== '') {
        $example->message = '协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。';
    } else {
        $example->message = '授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。';
    }
    return $response;
}

/** 一键绑卡。
 * 银行需在项目支持列表内。选择一键绑卡，仍提供姓名、证件和手机号；不默认附加银行卡号。
 */
function scenario_one_click(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-OPEN-ONE-CLICK',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        'project_no' => 'DEMO-PROJECT',
        // 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        'template_id' => 'DEMO-TEMPLATE',
        // 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        'bind_card_method' => '2',
        // 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        'card_name' => '离线演示用户',
        // 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        'bank_id' => '00000000',
        // 选填：D为借记卡；按实际卡类型选择C/D/S。
        'dc_type' => 'D',
        // 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        'page_ret_url' => 'https://example.invalid/return',
    ]);

    // 敏感明文独立提供，公共客户端会用平台公钥加密，不写入日志。
    $sensitiveData = $example->sensitive([
        // 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        'cert_no_rsa' => 'SYNTHETIC-ID',
        // 必填敏感明文：手机号；不要同时在data中再传同名密文。
        'mobile_no_rsa' => 'SYNTHETIC-MOBILE',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_no' => 'DEMO-CONTRACT',
        'user_no' => 'DEMO-USER',
        'agreement_url' => 'https://example.invalid/authorize?token=synthetic',
        'auth_token' => 'DEMO-AUTH-TOKEN'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->openSubscription($requestData, $sensitiveData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (is_string($response->agreement_url ?? null) && $response->agreement_url !== '') {
        $example->message = '协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。';
    } else {
        $example->message = '授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。';
    }
    return $response;
}

/** 有效token再次调用。
 * 同一用户前次返回的token仍在2小时有效期内。此次请求使用新的请求流水；不能把token当作任意用户的授权。
 */
function scenario_token(DemoUtil $example): \stdClass
{
    // 第1步：逐字段准备请求。live用请求文件中的完整data替换下面的离线对象。
    $requestData = $example->business([
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        'req_seq_id' => 'DEMO-OPEN-TOKEN',
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        'req_date' => '20261115',
        // 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        'project_no' => 'DEMO-PROJECT',
        // 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        'template_id' => 'DEMO-TEMPLATE',
        // 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        'bind_card_method' => '2',
        // 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        'card_name' => '离线演示用户',
        // 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        'bank_id' => '00000000',
        // 选填：D为借记卡；按实际卡类型选择C/D/S。
        'dc_type' => 'D',
        // 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        'page_ret_url' => 'https://example.invalid/return',
        // 选填：同一用户再次调用时使用先前返回的token，文档有效期2小时；不可跨用户复用。
        'auth_token' => 'DEMO-AUTH-TOKEN',
    ]);

    // 敏感明文独立提供，公共客户端会用平台公钥加密，不写入日志。
    $sensitiveData = $example->sensitive([
        // 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        'cert_no_rsa' => 'SYNTHETIC-ID',
        // 必填敏感明文：手机号；不要同时在data中再传同名密文。
        'mobile_no_rsa' => 'SYNTHETIC-MOBILE',
    ]);

    // 第2步：明确本场景的离线返回。真实调用忽略此模拟值，始终使用平台响应。
    $example->reply((object)[
        'resp_code' => '00000000',
        'multi_period_no' => 'DEMO-CONTRACT',
        'user_no' => 'DEMO-USER',
        'agreement_url' => 'https://example.invalid/authorize?token=synthetic',
        'auth_token' => 'DEMO-AUTH-TOKEN'
    ]);

    // 第3步：直接调用具名接口；发送前校验请求，返回先验签。
    $response = $example->client->openSubscription($requestData, $sensitiveData);

    // 第4步：读取实际业务状态。缺字段/未知状态保留待确认，不做返回字段表强校验。
    if (($response->resp_code ?? null) !== '00000000') {
        $example->message = '响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。';
    } elseif (is_string($response->agreement_url ?? null) && $response->agreement_url !== '') {
        $example->message = '协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。';
    } else {
        $example->message = '授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。';
    }
    return $response;
}

// 只有直接运行本文件才执行；业务项目或测试require本文件不会发送请求。
if (realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    try {
        $scenarios = [
            'card' => '卡号绑卡',
            'one-click' => '一键绑卡',
            'token' => '有效token再次调用',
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
            'card' => scenario_card($example),
            'one-click' => scenario_one_click($example),
            'token' => scenario_token($example),
        };
        $example->display($response);
    } catch (\Throwable $error) {
        fwrite(STDERR, DemoUtil::failure($error).PHP_EOL);
        exit(1);
    }
}
