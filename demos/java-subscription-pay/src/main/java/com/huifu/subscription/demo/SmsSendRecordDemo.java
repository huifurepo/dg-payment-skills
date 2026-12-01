package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 短信发送日志上送：/kac-institutepay-ser/api/contract/sms/send/record
 * IDE可直接运行本类main；命令：bin/run.sh SmsSendRecordDemo --scenario first
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class SmsSendRecordDemo {

    /** 首次扣费通知记录。
     * 商户短信供应商已经确认发送成功，才上送首次扣费通知记录。本接口不会替商户发送短信。
     */
    public static Map<String, Object> scenarioFirst(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-SMS-FIRST");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        // 必填：实际短信发送成功时间；Demo按14位年月日时分秒处理，原文格式差异见README。
        requestData.put("send_time", "20261115120000");
        // 必填：1首次扣费通知，2扣费预通知；选择与已发送短信一致的类型。
        requestData.put("sms_notification_type", "1");
        // 必填：S表示短信已经发送成功；发送失败时不能用此接口假报成功。
        requestData.put("status", "S");
        // 必填：实际发送的短信内容；包含商户名称及金额，具体文案按对接要求确认。
        requestData.put("msg_body", "演示商户：扣费通知，金额10.00元（离线文案）");
        requestData = example.business(requestData);

        // 敏感明文独立提供，客户端用平台公钥加密；不要写进日志。
        Map<String, String> sensitiveData = new LinkedHashMap<>();
        // 必填敏感明文：短信实际接收号码；使用平台公钥加密，不发送明文。
        sensitiveData.put("user_mobile_rsa", "SYNTHETIC-MOBILE");
        sensitiveData = example.sensitive(sensitiveData);

        // 仅本地审计引用，不进data；live需要真实发送成功的回执。
        String receiptId = example.receipt("MOCK-SENT-FIRST");

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.recordSms(requestData, receiptId, sensitiveData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else {
            example.message = "短信日志已受理：保存本地发送回执和上送记录；真实短信由商户发送，日志不会触发扣款。";
        }
        return response;
    }

    /** 扣费预通知记录。
     * 本期扣费预通知已经发送成功，保存真实发送回执再上送日志。日志不触发扣款，扣款遵循账单原计划。
     */
    public static Map<String, Object> scenarioReminder(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-SMS-REMINDER");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        // 必填：实际短信发送成功时间；Demo按14位年月日时分秒处理，原文格式差异见README。
        requestData.put("send_time", "20261115120000");
        // 必填：1首次扣费通知，2扣费预通知；选择与已发送短信一致的类型。
        requestData.put("sms_notification_type", "2");
        // 必填：S表示短信已经发送成功；发送失败时不能用此接口假报成功。
        requestData.put("status", "S");
        // 必填：实际发送的短信内容；包含商户名称及金额，具体文案按对接要求确认。
        requestData.put("msg_body", "演示商户：扣费预通知，金额10.00元（离线文案）");
        requestData = example.business(requestData);

        // 敏感明文独立提供，客户端用平台公钥加密；不要写进日志。
        Map<String, String> sensitiveData = new LinkedHashMap<>();
        // 必填敏感明文：短信实际接收号码；使用平台公钥加密，不发送明文。
        sensitiveData.put("user_mobile_rsa", "SYNTHETIC-MOBILE");
        sensitiveData = example.sensitive(sensitiveData);

        // 仅本地审计引用，不进data；live需要真实发送成功的回执。
        String receiptId = example.receipt("MOCK-SENT-REMINDER");

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.recordSms(requestData, receiptId, sensitiveData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else {
            example.message = "短信日志已受理：保存本地发送回执和上送记录；真实短信由商户发送，日志不会触发扣款。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "first", "reminder");
            if (options.list) {
                System.out.println("first：首次扣费通知记录");
                System.out.println("reminder：扣费预通知记录");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "first":
                        response = scenarioFirst(example);
                        break;
                    case "reminder":
                        response = scenarioReminder(example);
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
