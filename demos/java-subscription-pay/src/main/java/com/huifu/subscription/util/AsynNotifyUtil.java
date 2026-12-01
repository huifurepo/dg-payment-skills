package com.huifu.subscription.util;

import java.security.MessageDigest;
import java.security.PublicKey;
import java.util.Arrays;
import java.util.Map;

/** 只负责通知验签和应答时序；业务处理由调用方传入，不创建存储层。 */
public final class AsynNotifyUtil {
    private AsynNotifyUtil() { }
    @FunctionalInterface
    public interface BusinessHandler {
        // 实际项目在可靠处理后返回true；失败或异常不应答成功。
        boolean process(Map<String, Object> data) throws Exception;
    }
    public static String handle(String raw, String sign, PublicKey publicKey, BusinessHandler business,
            String projectNo, String huifuId) throws Exception {
        // raw必须是框架表单解码一次得到的resp_data；不能再次URL解码或重新编码。
        if (JsonUtil.utf8(raw).length > 1048576 || !RsaUtil.verify(raw, sign, publicKey)) {
            throw new IllegalArgumentException("Notification signature invalid");
        }
        Map<String, Object> data = JsonUtil.object(JsonUtil.parseResponse(raw));
        if (!Arrays.asList("BindCard", "BillRelease", "AutomaticDeduction", "InPreRefund", "IcsAutoRefund").contains(data.get("msg_type"))) {
            throw new IllegalArgumentException("Unknown notification type");
        }
        if ((!projectNo.isEmpty() && data.containsKey("project_no") && !projectNo.equals(data.get("project_no")))
                || (!huifuId.isEmpty() && data.containsKey("huifu_id") && !huifuId.equals(data.get("huifu_id")))) {
            throw new IllegalArgumentException("Notification identity mismatch");
        }
        // 不按字段表校验返回。调用方负责原单、身份、金额与幂等，不接业务不能直接ACK。
        if (!business.process(data)) {
            throw new IllegalStateException("Business processing incomplete; do not ACK");
        }
        byte[] digest = MessageDigest.getInstance("SHA-256").digest(JsonUtil.utf8(raw));
        StringBuilder ack = new StringBuilder("RECV_ORD_ID_");
        for (byte value : digest) {
            ack.append(String.format("%02x", value & 0xff));
        }
        // 稳定ACK不是去重实现；重复通知仍须由调用方业务方法幂等处理。
        return ack.toString();
    }
}
