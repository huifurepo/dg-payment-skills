package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 退款查询：/kac-institutepay-ser/api/refund/query
 * IDE可直接运行本类main；命令：bin/run.sh RefundQueryDemo --scenario success
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class RefundQueryDemo {

    /** 退款成功。
     * 使用原退款记录中的定位流水查询，只有实际业务状态S表示该笔退款成功。
     */
    public static Map<String, Object> scenarioSuccess(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-REFQUERY-SUCCESS");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        requestData.put("refund_seq_id", "DEMO-REFUND");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "trans_stat", "S",
            "refund_amt", "2.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryRefund(requestData);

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
     * 仍在处理中时继续按原单查询或等待可信通知，不更换退款流水重新申请。
     */
    public static Map<String, Object> scenarioPending(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-REFQUERY-PENDING");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        requestData.put("refund_seq_id", "DEMO-REFUND");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "trans_stat", "P"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryRefund(requestData);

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

    /** 退款失败。
     * 查询接口本身成功，查询到的退款却失败；按原记录排查原因，不将resp_code成功映射为退款成功。
     */
    public static Map<String, Object> scenarioFailed(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-REFQUERY-FAILED");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：原退款定位流水，从已保存的退款业务记录取得；不要生成一个新值来查旧退款。
        requestData.put("refund_seq_id", "DEMO-REFUND");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "trans_stat", "F"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryRefund(requestData);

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
            DemoUtil.Options options = DemoUtil.options(arguments, "success", "pending", "failed");
            if (options.list) {
                System.out.println("success：退款成功");
                System.out.println("pending：退款处理中");
                System.out.println("failed：退款失败");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "success":
                        response = scenarioSuccess(example);
                        break;
                    case "pending":
                        response = scenarioPending(example);
                        break;
                    case "failed":
                        response = scenarioFailed(example);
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
