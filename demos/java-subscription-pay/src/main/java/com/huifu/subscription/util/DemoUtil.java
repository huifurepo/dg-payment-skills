package com.huifu.subscription.util;


import java.nio.file.*;
import java.security.KeyPair;
import java.util.*;
import java.util.regex.*;

/** 公共配置、离线传输和展示；实际业务请求与分支写在每个接口文件中。 */
public final class DemoUtil implements AutoCloseable {
    public final SubscriptionClientUtil client;
    public final ConfigUtil config;
    public final boolean live;
    public final MockTransportUtil mock;
    public final KeyPair platform;
    public String message = "";
    public Map<String, Object> responseOverride;
    public boolean invalidSignature;
    private Map<String, Object> response;
    private final Map<String, Object> actualRequest;
    private final TransportUtil transport;

    public DemoUtil() {
        this(null, null, null);
    }

    public DemoUtil(Map<String, Object> actualRequest, ConfigUtil config, TransportUtil suppliedTransport) {
        live = config != null;
        this.actualRequest = actualRequest;
        if (live && actualRequest == null) {
            throw new IllegalArgumentException("Live requires explicit request data");
        }
        if (actualRequest != null) {
            Set<String> allowed = new HashSet<>(Arrays.asList("data", "sensitive", "successful_receipt_id"));
            if (!allowed.containsAll(actualRequest.keySet())) {
                throw new IllegalArgumentException("Request file requires data and known keys");
            }
            JsonUtil.object(actualRequest.get("data"));
            if (actualRequest.containsKey("sensitive")) {
                JsonUtil.object(actualRequest.get("sensitive"));
            }
            if (actualRequest.containsKey("successful_receipt_id")) {
                JsonUtil.string(actualRequest.get("successful_receipt_id"));
            }
        }
        if (config == null) {
            KeyPair merchant = RsaUtil.generate();
            platform = RsaUtil.generate();
            config = new ConfigUtil("DEMO-SYSTEM", merchant.getPrivate(), platform.getPublic(), null, null);
            mock = new MockTransportUtil((path, body) -> {
                Map<String, Object> envelope = JsonUtil.object(JsonUtil.parse(body));
                if (!RsaUtil.verify(JsonUtil.canonical(envelope.get("data")), JsonUtil.string(envelope.get("sign")), merchant.getPublic())) {
                    throw new IllegalArgumentException("Mock request signature invalid");
                }
                Map<String, Object> data = responseOverride != null ? responseOverride : response;
                if (data == null) {
                    throw new IllegalStateException("Scenario must provide an explicit mock response");
                }
                String signature = RsaUtil.sign(JsonUtil.canonical(data), platform.getPrivate());
                if (invalidSignature) {
                    signature = "eA==";
                }
                return JsonUtil.canonical(JsonUtil.map("data", data, "sign", signature));
            });
            transport = suppliedTransport != null ? suppliedTransport : mock;
        } else {
            platform = null;
            mock = null;
            transport = suppliedTransport != null ? suppliedTransport : new HttpUtil(config.baseUrl());
        }
        this.config = config;
        client = new SubscriptionClientUtil(config, transport);
    }

    public Map<String, Object> business(Map<String, Object> offlineData) {
        if (actualRequest == null) {
            return offlineData;
        }
        Map<String, Object> data = new LinkedHashMap<>(JsonUtil.object(actualRequest.get("data")));
        // 只允许原配置中的真实项目/模板作为默认值，不补离线样例字段。
        if (offlineData.containsKey("project_no") && !data.containsKey("project_no") && !config.projectNo.isEmpty()) {
            data.put("project_no", config.projectNo);
        }
        if (offlineData.containsKey("template_id") && !data.containsKey("template_id") && !config.templateId.isEmpty()) {
            data.put("template_id", config.templateId);
        }
        return data;
    }

    public Map<String, String> sensitive(Map<String, String> offlineData) {
        if (actualRequest == null) {
            return offlineData;
        }
        Map<String, String> result = new LinkedHashMap<>();
        if (actualRequest.containsKey("sensitive")) {
            for (Map.Entry<String, Object> field : JsonUtil.object(actualRequest.get("sensitive")).entrySet()) {
                result.put(field.getKey(), JsonUtil.string(field.getValue()));
            }
        }
        return result;
    }

    public String receipt(String offlineReceipt) {
        if (actualRequest == null) {
            return offlineReceipt;
        }
        return actualRequest.containsKey("successful_receipt_id") ? JsonUtil.string(actualRequest.get("successful_receipt_id")) : "";
    }

    public void reply(Map<String, Object> offlineResponse) {
        // 此值只供MockTransport读取，live响应始终来自平台。
        response = offlineResponse;
    }

    /** 构造展示副本，不改变原响应；未知字段默认隐藏。 */
    public static Object redact(Object value) {
        if (value instanceof List) {
            List<Object> copy = new ArrayList<>();
            for (Object item : (List<?>) value) {
                copy.add(redact(item));
            }
            return copy;
        }
        if (!(value instanceof Map)) {
            return value;
        }
        Set<String> visible = new HashSet<>(Arrays.asList(
            "resp_code", "status", "trans_stat", "bind_status", "multi_period_status", "bill_no",
            "multi_period_no", "project_no", "req_seq_id", "req_date", "refund_seq_id", "bill_amt",
            "charge_amt", "wait_charge_amt", "knock_off_amt", "refund_amt", "multi_period_info_details",
            "bill_infos", "bill_status", "pay_status", "pay_amt", "ord_amt", "msg_type"
        ));
        Map<String, Object> copy = new LinkedHashMap<>();
        for (Map.Entry<String, Object> field : JsonUtil.object(value).entrySet()) {
            copy.put(field.getKey(), visible.contains(field.getKey()) ? redact(field.getValue()) : "[已隐藏；原值保留在response变量中]");
        }
        return copy;
    }

    public void display(Map<String, Object> result) {
        System.out.println("模式：" + (live ? "live" : "mock（临时密钥，本地模拟）"));
        System.out.println("签验：已通过；仍需按业务状态判断结果");
        System.out.println("下一步：" + message);
        System.out.println("返回数据（脱敏展示，金额不经浮点转换）：");
        for (Map.Entry<String, Object> field : JsonUtil.object(redact(result)).entrySet()) {
            System.out.println("  " + field.getKey() + ": " + JsonUtil.canonical(field.getValue()));
        }
    }

    public static final class Options {
        public String scenario;
        public Path request;
        public boolean list;
        public boolean live;
    }

    public static Options options(String[] arguments, String... scenarios) {
        Options options = new Options();
        options.scenario = scenarios[0];
        for (int index = 0; index < arguments.length; index++) {
            String argument = arguments[index];
            if (argument.equals("--list") || argument.equals("--help")) {
                options.list = true;
            } else if (argument.equals("--live")) {
                options.live = true;
            } else if (argument.equals("--scenario") || argument.equals("--request")) {
                if (++index >= arguments.length) {
                    throw new IllegalArgumentException("Missing option value");
                }
                if (argument.equals("--scenario")) {
                    options.scenario = arguments[index];
                } else {
                    options.request = Paths.get(arguments[index]);
                }
            } else {
                throw new IllegalArgumentException("Unknown example option");
            }
        }
        if (!Arrays.asList(scenarios).contains(options.scenario)) {
            throw new IllegalArgumentException("Unknown scenario; use --list");
        }
        return options;
    }

    public static DemoUtil fromOptions(Options options) throws Exception {
        if (!options.live) {
            if (options.request != null) {
                throw new IllegalArgumentException("Request file requires --live");
            }
            return new DemoUtil();
        }
        if (options.request == null) {
            throw new IllegalArgumentException("Live requires --request readable.json");
        }
        Map<String, Object> request = JsonUtil.object(JsonUtil.parse(JsonUtil.utf8(Files.readAllBytes(options.request))));
        return new DemoUtil(request, ConfigUtil.fromEnv(), null);
    }

    public static String failure(Exception error) {
        String message = String.valueOf(error.getMessage());
        if (message.startsWith("Business processing incomplete")) return "业务处理未完成：本次不返回成功ACK，请检查接入的业务处理函数。";
        if (message.startsWith("Notification CLI is offline")) {
            return "通知场景仅供离线演示；真实平台表单请交给 CommonAsynDemo 的业务适配函数。";
        }
        Matcher field = Pattern.compile("^(?:Missing |Expected string: |Length invalid: |Invalid calendar value: |Invalid decimal amount: )([a-z_]+)$").matcher(message);
        if (field.matches()) {
            return "请求参数有误：检查字段 " + field.group(1) + " 的必填、字符串类型、长度及格式。";
        }
        if (message.toLowerCase(Locale.ROOT).contains("signature")) {
            return "签验失败：检查平台公钥与网关环境，不处理为成功，也不跳过验签。";
        }
        if (message.contains("scenario") || message.contains("option")) {
            return "场景参数有误：使用 --list 查看场景，--scenario 后填写一个场景标识。";
        }
        if (error instanceof IllegalArgumentException) {
            return "配置或请求参数有误：检查字段说明、--live、--request、原名密钥配置和host；真实调用不会补用演示参数。";
        }
        return "网络、HTTP或本地处理未得到可信结果：保留原单标识，按接口文件说明查询补偿，不自动重发资金请求。";
    }

    @Override
    public void close() throws Exception {
        if (transport instanceof AutoCloseable) {
            ((AutoCloseable) transport).close();
        }
    }
}
