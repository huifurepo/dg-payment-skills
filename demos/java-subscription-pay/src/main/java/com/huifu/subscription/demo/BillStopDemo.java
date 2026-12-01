package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 账单终止：/kac-institutepay-ser/api/bill/stop
 * IDE可直接运行本类main；命令：bin/run.sh BillStopDemo --scenario stop
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class BillStopDemo {

    /** 终止指定一期。
     * 业务确认只终止指定一期。已支付账单应走退款，不能以终止代替退款；其他期次与合同需分别处理。
     */
    public static Map<String, Object> scenarioStop(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-STOPBILL-STOP");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bill_no", "DEMO-BILL",
            "status", "STOP"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.stopBill(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("STOP".equals(response.get("status"))) {
            example.message = "该期账单已终止：仅处理这个bill_no；其他账单和合同状态分别确认。";
        } else {
            example.message = "终止结果待确认：使用queryBill查原账单；已支付账单另走退款。";
        }
        return response;
    }

    /** 终止超时后查询。
     * 保存前次终止的账单号，此处仅查账单；查询返回STOP才按实际业务确认已终止。
     */
    public static Map<String, Object> scenarioAfterTimeout(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-STOPBILL-AFTER-TIMEOUT");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bill_no", "DEMO-BILL",
            "status", "STOP"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryBill(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("STOP".equals(response.get("status"))) {
            example.message = "该期账单已终止：仅处理这个bill_no；其他账单和合同状态分别确认。";
        } else {
            example.message = "终止结果待确认：使用queryBill查原账单；已支付账单另走退款。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "stop", "after-timeout");
            if (options.list) {
                System.out.println("stop：终止指定一期");
                System.out.println("after-timeout：终止超时后查询");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "stop":
                        response = scenarioStop(example);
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
