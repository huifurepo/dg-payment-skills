package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 退款：/kac-institutepay-ser/api/refund
 * IDE可直接运行本类main；命令：bin/run.sh RefundDemo --scenario full
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class RefundDemo {
    // 可选custom_notify_url为交易异步地址；传输未确认时使用查单补偿，不套用后台推送协议。

    /** 全额退款。
     * 离线假设原账单已付10.00、尚未退款。真实退款额必须从本地已核实可退额度取得；保存本次退款定位信息。
     */
    public static Map<String, Object> scenarioFull(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-REFUND-FULL");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        // 必填：退款金额字符串，保留两位小数且大于0；真实值来自已核实的可退额度。
        requestData.put("refund_amt", "10.00");
        // 选填：便于对账的退款原因，不放证件号等个人资料。
        requestData.put("remark", "演示：退还已核实可退余额");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "trans_stat", "S",
            "refund_amt", "10.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.refund(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("S".equals(response.get("trans_stat"))) {
            example.message = "该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。";
        } else if ("P".equals(response.get("trans_stat"))) {
            example.message = "退款仍在处理中：保存原退款定位流水，使用queryRefund查询；不重复申请。";
        } else if ("F".equals(response.get("trans_stat"))) {
            example.message = "该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。";
        } else {
            example.message = "退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。";
        }
        return response;
    }

    /** 部分退款。
     * 离线演示从10.00已付账单中退2.00；后续仍需按原支付累计退款，不因本次金额较小而跳过业务额度检查。
     */
    public static Map<String, Object> scenarioPartial(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-REFUND-PARTIAL");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        // 必填：退款金额字符串，保留两位小数且大于0；真实值来自已核实的可退额度。
        requestData.put("refund_amt", "2.00");
        // 选填：便于对账的退款原因，不放证件号等个人资料。
        requestData.put("remark", "演示：部分退款");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "trans_stat", "S",
            "refund_amt", "2.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.refund(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("S".equals(response.get("trans_stat"))) {
            example.message = "该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。";
        } else if ("P".equals(response.get("trans_stat"))) {
            example.message = "退款仍在处理中：保存原退款定位流水，使用queryRefund查询；不重复申请。";
        } else if ("F".equals(response.get("trans_stat"))) {
            example.message = "该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。";
        } else {
            example.message = "退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。";
        }
        return response;
    }

    /** 退款处理中。
     * 平台受理但尚未完成。不要再发一笔新退款；使用已保存的原退款流水调用退款查询。
     */
    public static Map<String, Object> scenarioPending(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-REFUND-PENDING");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        // 必填：退款金额字符串，保留两位小数且大于0；真实值来自已核实的可退额度。
        requestData.put("refund_amt", "2.00");
        // 选填：便于对账的退款原因，不放证件号等个人资料。
        requestData.put("remark", "演示：处理中");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "trans_stat", "P",
            "refund_amt", "2.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.refund(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("S".equals(response.get("trans_stat"))) {
            example.message = "该笔退款成功：记录实际退款结果，累计退款以业务账本为准；不自动解约。";
        } else if ("P".equals(response.get("trans_stat"))) {
            example.message = "退款仍在处理中：保存原退款定位流水，使用queryRefund查询；不重复申请。";
        } else if ("F".equals(response.get("trans_stat"))) {
            example.message = "该笔退款失败：查看受控保存的原响应和退款记录，排查后由业务决定后续操作。";
        } else {
            example.message = "退款状态缺失或未知：结果待确认，继续查原退款；不能只凭响应码认定成功。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "full", "partial", "pending");
            if (options.list) {
                System.out.println("full：全额退款");
                System.out.println("partial：部分退款");
                System.out.println("pending：退款处理中");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "full":
                        response = scenarioFull(example);
                        break;
                    case "partial":
                        response = scenarioPartial(example);
                        break;
                    case "pending":
                        response = scenarioPending(example);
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
