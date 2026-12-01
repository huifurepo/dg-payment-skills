package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.util.*;

/**
 * 多期账单查询：/kac-institutepay-ser/api/multiperiod/query
 * IDE可直接运行本类main；命令：bin/run.sh MultiperiodQueryDemo --scenario details
 * --list只列举场景。真实调用需--live和显式 --request /私有目录/request.json。
 * 请求文件含data及按需的sensitive/successful_receipt_id；全部真实值由调用方提供。
 * 下方明确的合成参数仅供mock；live完整替换它，场景名称不能改变平台真实结果。
 * 公共客户端负责请求校验、双请求头、加密及签验，本文件展开业务过程。
 */
public final class MultiperiodQueryDemo {

    /** 读取各期账单。
     * 已取得合同号，读取账单明细；保存每期bill_no供短信日志、查账单及退款使用。
     */
    public static Map<String, Object> scenarioDetails(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-MULTI-DETAILS");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        requestData.put("multi_period_no", "DEMO-CONTRACT");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "multi_period_status", "PROCESS",
            "multi_period_info_details", Arrays.asList(JsonUtil.map(
                "bill_no", "DEMO-BILL",
                "bill_amt", "10.00"
            ))
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryMultiperiod(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if (response.get("multi_period_info_details") instanceof List && !((List<?>) response.get("multi_period_info_details")).isEmpty()) {
            List<String> billNumbers = new ArrayList<>();
            for (Object detail : (List<?>) response.get("multi_period_info_details")) {
                // 只读取可用项；其他项保留在原响应，不抛字段表校验错误。
                if (detail instanceof Map) {
                    Object billNumber = ((Map<?, ?>) detail).get("bill_no");
                    if (billNumber instanceof String) {
                        billNumbers.add((String) billNumber);
                    }
                }
            }
            example.message = "已取得账单列表：逐项读取实际bill_no；缺字段的项保留待核对，不编造账单。";
            example.message += " 可读取的账单号数量：" + billNumbers.size();
        } else {
            example.message = "没有可用账单列表：等待出账通知或按原合同查询，不猜测账单号。";
        }
        return response;
    }

    /** 暂未取得明细。
     * 本地模拟尚无明细。不要根据模板或金额自行生成平台账单号；后续按合同查询或等待出账通知。
     */
    public static Map<String, Object> scenarioEmpty(DemoUtil example) throws Exception {
        // 第1步：逐字段准备请求；live使用请求文件完整data，不从离线样例补值。
        Map<String, Object> requestData = new LinkedHashMap<>();
        // 必填：本次请求流水，由业务系统生成并保存；不要拿原交易流水代替本次查询流水。
        requestData.put("req_seq_id", "DEMO-MULTI-EMPTY");
        // 必填：本次请求日期，yyyyMMdd；真实调用使用业务约定时区的日期。
        requestData.put("req_date", "20261115");
        // 必填：要查询/关闭的合同号，从开通返回或可信原订单取得。
        requestData.put("multi_period_no", "DEMO-CONTRACT");
        requestData = example.business(requestData);

        // 第2步：本场景明确的离线返回；live只使用真实平台响应。
        example.reply(JsonUtil.map(
            "resp_code", "00000000",
            "multi_period_info_details", Collections.emptyList()
        ));

        // 第3步：直接调用具名接口，返回前公共客户端已完成验签。
        Map<String, Object> response = example.client.queryMultiperiod(requestData);

        // 第4步：读取实际状态；缺字段和类型变化进入待确认，不重新强校验返回。
        if (!"00000000".equals(response.get("resp_code"))) {
            example.message = "响应码未成功、缺失或类型变化：保留完整返回，查看业务记录；网络结果未知时按原单查询，不自动重发。";
        } else if (response.get("multi_period_info_details") instanceof List && !((List<?>) response.get("multi_period_info_details")).isEmpty()) {
            List<String> billNumbers = new ArrayList<>();
            for (Object detail : (List<?>) response.get("multi_period_info_details")) {
                // 只读取可用项；其他项保留在原响应，不抛字段表校验错误。
                if (detail instanceof Map) {
                    Object billNumber = ((Map<?, ?>) detail).get("bill_no");
                    if (billNumber instanceof String) {
                        billNumbers.add((String) billNumber);
                    }
                }
            }
            example.message = "已取得账单列表：逐项读取实际bill_no；缺字段的项保留待核对，不编造账单。";
            example.message += " 可读取的账单号数量：" + billNumbers.size();
        } else {
            example.message = "没有可用账单列表：等待出账通知或按原合同查询，不猜测账单号。";
        }
        return response;
    }

    public static int run(String[] arguments) {
        try {
            DemoUtil.Options options = DemoUtil.options(arguments, "details", "empty");
            if (options.list) {
                System.out.println("details：读取各期账单");
                System.out.println("empty：暂未取得明细");
                return 0;
            }
            try (DemoUtil example = DemoUtil.fromOptions(options)) {
                Map<String, Object> response;
                switch (options.scenario) {
                    case "details":
                        response = scenarioDetails(example);
                        break;
                    case "empty":
                        response = scenarioEmpty(example);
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
