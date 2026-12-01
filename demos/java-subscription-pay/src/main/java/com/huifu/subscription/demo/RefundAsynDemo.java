package com.huifu.subscription.demo;

import com.huifu.subscription.util.*;
import java.security.KeyPair;
import java.security.PublicKey;
import java.util.*;

/** 普通退款通知（InPreRefund），运行：bin/run.sh RefundAsynDemo --list
 * org_hf_seq_id关联原支付，hf_seq_id定位这笔退款。pay_amt为退款额；bill_infos.bill_amt是原账单额，不能当退款分摊。
 * 所有通知共用平台后台推送协议；本文件没有创建一个新的平台URL。
 */
public final class RefundAsynDemo {
    private RefundAsynDemo() { }
    public static String receive(String respData, String sign, PublicKey publicKey,
            AsynNotifyUtil.BusinessHandler business, String projectNo, String huifuId) throws Exception {
        // 第1步：验平台原文签名；不要再次URL解码或重新JSON编码resp_data。
        return AsynNotifyUtil.handle(respData, sign, publicKey, data -> {
            if (!"InPreRefund".equals(data.get("msg_type"))) {
                throw new IllegalArgumentException("Notification delivered to wrong handler");
            }
            // 第2步：接入项目业务方法。核对身份/原单/金额，幂等处理后返回true。
            // 未接业务或失败时返回false/抛异常；验签成功不等于入账成功。
            return business.process(data);
        }, projectNo, huifuId);
        // 第3步：可靠处理成功才得到ACK，框架再返回HTTP200及该字符串。
    }
    public static String runScenario(String scenario) throws Exception {
        if (!Arrays.asList("success", "business-failed", "invalid-signature").contains(scenario)) {
            throw new IllegalArgumentException("Unknown scenario");
        }
        // 下方仅模拟平台；真实通知不由商户签名，本文件不保存业务记录。
        KeyPair platform = RsaUtil.generate();
        Map<String, Object> notification = JsonUtil.map("msg_type", "InPreRefund", "project_no", "DEMO-PROJECT", "user_no", "DEMO-USER", "org_hf_seq_id", "DEMO-PAYMENT", "hf_seq_id", "DEMO-REFUND", "pay_amt", "2.00", "pay_status", "S", "bill_infos", Collections.singletonList(JsonUtil.map("bill_no", "DEMO-BILL", "multi_period_no", "DEMO-CONTRACT", "bill_amt", "10.00")));
        String raw = JsonUtil.canonical(notification);
        String sign = scenario.equals("invalid-signature") ? "eA==" : RsaUtil.sign(raw, platform.getPrivate());
        // success模拟业务已处理；business-failed模拟业务失败，不能返回ACK。
        return receive(raw, sign, platform.getPublic(), data -> !scenario.equals("business-failed"), "", "");
    }
    public static int run(String[] arguments) {
        try {
            DemoUtil.Options selected = DemoUtil.options(arguments, "success", "business-failed", "invalid-signature");
            if (selected.list) {
                System.out.println("success：业务成功\nbusiness-failed：业务失败不ACK\ninvalid-signature：验签失败不ACK");
                return 0;
            }
            if (selected.live || selected.request != null) {
                throw new IllegalArgumentException("Notification CLI is offline; integrate receive into your callback");
            }
            System.out.println(runScenario(selected.scenario));
            System.out.println("这是离线应答演示；真实项目请向receive传入实际业务处理方法。");
            return 0;
        } catch (Exception error) {
            System.err.println(DemoUtil.failure(error));
            return 1;
        }
    }
    public static void main(String[] arguments) { System.exit(run(arguments)); }
}
