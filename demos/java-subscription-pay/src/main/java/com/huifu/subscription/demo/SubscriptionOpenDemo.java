package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 开通用户订阅：/kac-institutepay-ser/api/subscription/open
 * IDE可直接运行本类main；命令：bin/run.sh SubscriptionOpenDemo --scenario card
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class SubscriptionOpenDemo {
    // 选填：multi_period_name为名称；multi_period_no为自定义唯一合同号。
    // bill_nos是分号分隔的唯一账单号，数量与已有模板相符，总长度不超过2000字符。
    // custom_notify_url与后台推送分开；page_ret_url是浏览器回跳，不证明业务成功。
    // deduction_first_force仅Y启用绑卡即扣，需确认短信时序和0–6点限制；默认省略。
    // 已加密*_rsa可以放data，同一字段不要同时放入sensitive。

    /** 卡号绑卡。
     * 已取得用户授权和项目配置，使用卡号绑卡。先准备已有模板；返回授权链接后仍需用户完成页面授权。
     */
    public static Map<String, Object> scenarioCard(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-OPEN-CARD");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        requestData.put("project_no", "DEMO-PROJECT");
        // 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        requestData.put("template_id", "DEMO-TEMPLATE");
        // 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        requestData.put("bind_card_method", "1");
        // 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        requestData.put("card_name", "离线演示用户");
        // 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        requestData.put("bank_id", "00000000");
        // 选填：D为借记卡；按实际卡类型选择C/D/S。
        requestData.put("dc_type", "D");
        // 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        requestData.put("page_ret_url", "https://example.invalid/return");
        requestData = example.business(requestData);

        // 敏感明文独立提供，客户端用平台公钥加密；不要写进日志。
        Map<String, String> sensitiveData = new LinkedHashMap<>();
        // 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        sensitiveData.put("cert_no_rsa", "SYNTHETIC-ID");
        // 必填敏感明文：手机号；不要同时在data中再传同名密文。
        sensitiveData.put("mobile_no_rsa", "SYNTHETIC-MOBILE");
        // 卡号绑卡时必填：银行卡明文，由客户端加密；一键绑卡场景不默认填此字段。
        sensitiveData.put("card_no_rsa", "SYNTHETIC-CARD");
        sensitiveData = example.sensitive(sensitiveData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "multi_period_no", "DEMO-CONTRACT",
            "user_no", "DEMO-USER",
            "agreement_url", "https://example.invalid/authorize?token=synthetic",
            "auth_token", "DEMO-AUTH-TOKEN"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.openSubscription(requestData, sensitiveData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if (response.get("agreement_url") instanceof String && !((String) response.get("agreement_url")).isEmpty()) {
            example.message = "协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。";
        } else {
            example.message = "授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。";
        }
        return response;
    }

    /** 一键绑卡。
     * 银行需在项目支持列表内。选择一键绑卡，仍提供姓名、证件和手机号；不默认附加银行卡号。
     */
    public static Map<String, Object> scenarioOneClick(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-OPEN-ONE-CLICK");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        requestData.put("project_no", "DEMO-PROJECT");
        // 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        requestData.put("template_id", "DEMO-TEMPLATE");
        // 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        requestData.put("bind_card_method", "2");
        // 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        requestData.put("card_name", "离线演示用户");
        // 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        requestData.put("bank_id", "00000000");
        // 选填：D为借记卡；按实际卡类型选择C/D/S。
        requestData.put("dc_type", "D");
        // 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        requestData.put("page_ret_url", "https://example.invalid/return");
        requestData = example.business(requestData);

        // 敏感明文独立提供，客户端用平台公钥加密；不要写进日志。
        Map<String, String> sensitiveData = new LinkedHashMap<>();
        // 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        sensitiveData.put("cert_no_rsa", "SYNTHETIC-ID");
        // 必填敏感明文：手机号；不要同时在data中再传同名密文。
        sensitiveData.put("mobile_no_rsa", "SYNTHETIC-MOBILE");
        sensitiveData = example.sensitive(sensitiveData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "multi_period_no", "DEMO-CONTRACT",
            "user_no", "DEMO-USER",
            "agreement_url", "https://example.invalid/authorize?token=synthetic",
            "auth_token", "DEMO-AUTH-TOKEN"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.openSubscription(requestData, sensitiveData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if (response.get("agreement_url") instanceof String && !((String) response.get("agreement_url")).isEmpty()) {
            example.message = "协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。";
        } else {
            example.message = "授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。";
        }
        return response;
    }

    /** 有效token再次调用。
     * 同一用户前次返回的token仍在2小时有效期内。此次请求使用新的请求流水；不能把token当作任意用户的授权。
     */
    public static Map<String, Object> scenarioToken(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-OPEN-TOKEN");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：汇付分配的项目编号；它与公共参数 sys_id 不同。
        requestData.put("project_no", "DEMO-PROJECT");
        // 必填：控台或已有流程准备的模板号；本Demo不创建模板。
        requestData.put("template_id", "DEMO-TEMPLATE");
        // 选填：本场景明确选择绑卡方式，1为卡号绑卡，2为一键绑卡。
        requestData.put("bind_card_method", "2");
        // 必填：绑卡人姓名；离线示例为合成值，真实姓名由业务输入。
        requestData.put("card_name", "离线演示用户");
        // 必填：从项目实际支持的银行列表选择；00000000仅用于离线模拟。
        requestData.put("bank_id", "00000000");
        // 选填：D为借记卡；按实际卡类型选择C/D/S。
        requestData.put("dc_type", "D");
        // 选填：前端GET回跳地址；浏览器返回不代表绑卡或支付成功。
        requestData.put("page_ret_url", "https://example.invalid/return");
        // 选填：同一用户再次调用时使用先前返回的token，文档有效期2小时；不可跨用户复用。
        requestData.put("auth_token", "DEMO-AUTH-TOKEN");
        requestData = example.business(requestData);

        // 敏感明文独立提供，客户端用平台公钥加密；不要写进日志。
        Map<String, String> sensitiveData = new LinkedHashMap<>();
        // 必填敏感明文：身份证；客户端用平台公钥加密后写入同名wire字段。
        sensitiveData.put("cert_no_rsa", "SYNTHETIC-ID");
        // 必填敏感明文：手机号；不要同时在data中再传同名密文。
        sensitiveData.put("mobile_no_rsa", "SYNTHETIC-MOBILE");
        sensitiveData = example.sensitive(sensitiveData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "multi_period_no", "DEMO-CONTRACT",
            "user_no", "DEMO-USER",
            "agreement_url", "https://example.invalid/authorize?token=synthetic",
            "auth_token", "DEMO-AUTH-TOKEN"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.openSubscription(requestData, sensitiveData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if (response.get("agreement_url") instanceof String && !((String) response.get("agreement_url")).isEmpty()) {
            example.message = "协议入口已返回：从response读取agreement_url给用户授权；保存合同号和token，后续查订阅确认绑卡。";
        } else {
            example.message = "授权入口缺失或类型变化：保留响应，按原开通流水查订阅，不宣称已绑卡。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "card", "one-click", "token");
            if (options.list) {
                System.out.println("card：卡号绑卡");
                System.out.println("one-click：一键绑卡");
                System.out.println("token：有效token再次调用");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "card":
                        response = scenarioCard(example);
                        break;
                    case "one-click":
                        response = scenarioOneClick(example);
                        break;
                    case "token":
                        response = scenarioToken(example);
                        break;
                    default:
                        throw new IllegalArgumentException("Unknown scenario; use --list");
                }
                example.display(response);
                return 0;
            }
        } catch (Exception error) {
            System.err.println(DemoUtil.failure(error));
            return 1;
        }
    }

    public static void main(String[] arguments) {
        System.exit(run(arguments));
    }
}
