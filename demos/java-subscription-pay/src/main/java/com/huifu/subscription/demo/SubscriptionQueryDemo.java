package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 用户订阅查询：/kac-institutepay-ser/api/subscription/query
 * IDE可直接运行本类main；命令：bin/run.sh SubscriptionQueryDemo --scenario bound
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class SubscriptionQueryDemo {

    /** 已绑卡。
     * 按已保存的原开通流水查询，演示绑卡成功。绑卡成功仍不等于某一期付款成功。
     */
    public static Map<String, Object> scenarioBound(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-SUBQUERY-BOUND");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        requestData.put("org_req_seq_id", "DEMO-OPEN-001");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bind_status", "S",
            "multi_period_no", "DEMO-CONTRACT"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.querySubscription(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("S".equals(response.get("bind_status"))) {
            example.message = "已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。";
        } else if ("".equals(response.get("bind_status"))) {
            example.message = "尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。";
        } else {
            example.message = "绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。";
        }
        return response;
    }

    /** 尚未绑卡。
     * 用户尚未完成授权，演示文档允许的空绑卡状态。缺失状态只提示待确认，不据此抛字段校验错误。
     */
    public static Map<String, Object> scenarioUnbound(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-SUBQUERY-UNBOUND");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        requestData.put("org_req_seq_id", "DEMO-OPEN-001");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bind_status", ""
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.querySubscription(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("S".equals(response.get("bind_status"))) {
            example.message = "已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。";
        } else if ("".equals(response.get("bind_status"))) {
            example.message = "尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。";
        } else {
            example.message = "绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。";
        }
        return response;
    }

    /** 开通超时后查询。
     * 原开通请求超时但结果未知；本场景只查保存的原流水，不重新开通，也不替换原业务单。
     */
    public static Map<String, Object> scenarioAfterTimeout(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-SUBQUERY-AFTER-TIMEOUT");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：原开通请求的 req_seq_id，从本地原订单读取；不是本次查询流水。
        requestData.put("org_req_seq_id", "DEMO-OPEN-UNKNOWN");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bind_status", "S",
            "multi_period_no", "DEMO-CONTRACT"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.querySubscription(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("S".equals(response.get("bind_status"))) {
            example.message = "已绑卡：保存实际合同关联，后续按合同取得各期账单；绑卡不等于支付成功。";
        } else if ("".equals(response.get("bind_status"))) {
            example.message = "尚未完成绑卡：引导用户完成授权，随后仍按原开通流水查询。";
        } else {
            example.message = "绑卡状态缺失或未知：保留原始返回，按原开通流水继续确认。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "bound", "unbound", "after-timeout");
            if (options.list) {
                System.out.println("bound：已绑卡");
                System.out.println("unbound：尚未绑卡");
                System.out.println("after-timeout：开通超时后查询");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "bound":
                        response = scenarioBound(example);
                        break;
                    case "unbound":
                        response = scenarioUnbound(example);
                        break;
                    case "after-timeout":
                        response = scenarioAfterTimeout(example);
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
