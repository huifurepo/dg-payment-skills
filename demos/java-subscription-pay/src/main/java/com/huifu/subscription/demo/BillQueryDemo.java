package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 账单查询：/kac-institutepay-ser/api/bill/query2
 * IDE可直接运行本类main；命令：bin/run.sh BillQueryDemo --scenario waiting
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class BillQueryDemo {

    /** 待扣或部分扣款。
     * 账单尚未全额扣款。查看实际状态和金额，继续按账单查询，不把请求成功当作付款完成。
     */
    public static Map<String, Object> scenarioWaiting(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-BILL-WAITING");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bill_no", "DEMO-BILL",
            "status", "PORTION_CHARGE",
            "bill_amt", "10.00",
            "charge_amt", "2.00",
            "wait_charge_amt", "8.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryBill(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("WAIT_CHARGE".equals(response.get("status"))) {
            example.message = "账单待扣款：按原账单计划处理，后续查询或等待代扣通知。";
        } else if ("PORTION_CHARGE".equals(response.get("status"))) {
            example.message = "账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。";
        } else if ("ALREADY_CHARGE".equals(response.get("status"))) {
            example.message = "账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。";
        } else if ("REFUND".equals(response.get("status"))) {
            example.message = "账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。";
        } else {
            example.message = "账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。";
        }
        return response;
    }

    /** 已扣款及裸数字金额。
     * 模拟 bill_amt 和 charge_amt 返回裸数字 0.01，wait_charge_amt 返回字符串 "0.00"，按原始类型验签。
     */
    public static Map<String, Object> scenarioPaid(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-BILL-PAID");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bill_no", "DEMO-BILL",
            "status", "ALREADY_CHARGE",
            "bill_amt", new DecimalNumberUtil("0.01"),
            "charge_amt", new DecimalNumberUtil("0.01"),
            "wait_charge_amt", "0.00",
            "knock_off_amt", "0.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryBill(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("WAIT_CHARGE".equals(response.get("status"))) {
            example.message = "账单待扣款：按原账单计划处理，后续查询或等待代扣通知。";
        } else if ("PORTION_CHARGE".equals(response.get("status"))) {
            example.message = "账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。";
        } else if ("ALREADY_CHARGE".equals(response.get("status"))) {
            example.message = "账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。";
        } else if ("REFUND".equals(response.get("status"))) {
            example.message = "账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。";
        } else {
            example.message = "账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。";
        }
        return response;
    }

    /** 已退款。
     * 账单显示已退款时，仍用原退款流水查具体退款记录；退款不会自动关闭整个订阅。
     */
    public static Map<String, Object> scenarioRefunded(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-BILL-REFUNDED");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：具体一期账单号，从合同账单明细或可信原订单取得。
        requestData.put("bill_no", "DEMO-BILL");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "bill_no", "DEMO-BILL",
            "status", "REFUND",
            "bill_amt", "10.00"
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryBill(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if ("WAIT_CHARGE".equals(response.get("status"))) {
            example.message = "账单待扣款：按原账单计划处理，后续查询或等待代扣通知。";
        } else if ("PORTION_CHARGE".equals(response.get("status"))) {
            example.message = "账单只扣了部分金额：保留实际金额，后续按同一bill_no查询。";
        } else if ("ALREADY_CHARGE".equals(response.get("status"))) {
            example.message = "账单显示已扣款：结合可信原订单处理业务；返回金额保持服务端类型。";
        } else if ("REFUND".equals(response.get("status"))) {
            example.message = "账单显示已退款：用原退款定位流水查询具体退款，不自动关闭订阅。";
        } else {
            example.message = "账单状态缺失或未知：保留响应，按原bill_no继续核对，不当作支付成功。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "waiting", "paid", "refunded");
            if (options.list) {
                System.out.println("waiting：待扣或部分扣款");
                System.out.println("paid：已扣款及裸数字金额");
                System.out.println("refunded：已退款");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "waiting":
                        response = scenarioWaiting(example);
                        break;
                    case "paid":
                        response = scenarioPaid(example);
                        break;
                    case "refunded":
                        response = scenarioRefunded(example);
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
