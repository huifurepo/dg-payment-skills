package com.huifu.subscription.demo;

import com.huifu.subscription.util.AsynNotifyUtil;
import com.huifu.subscription.util.RsaUtil;
import java.util.Map;

/** 参考原包CommonAsynResultController；由项目框架将解析好的表单传入。 */
public final class CommonAsynDemo {
    private CommonAsynDemo() { }
    public static String processAsynResult(Map<String, String> form, AsynNotifyUtil.BusinessHandler business) throws Exception {
        // 表单由框架解码一次，不可再次URLDecoder.decode；business收到已验签通知。
        if (form.get("resp_data") == null || form.get("sign") == null) {
            throw new IllegalArgumentException("Expected resp_data and sign form strings");
        }
        String projectNo = System.getenv("projectNo");
        String huifuId = System.getenv("huifuId");
        return AsynNotifyUtil.handle(form.get("resp_data"), form.get("sign"), RsaUtil.publicKey(System.getenv("SYS_PUB_KEY")),
            business, projectNo == null ? "" : projectNo, huifuId == null ? "" : huifuId);
    }
    // 控制器调用processAsynResult(form, yourBusinessHandler)。成功时HTTP200返回ACK；
    // 验签或业务失败捕获异常并返回非200，不输出成功ACK。业务方法按msg_type分派。
    // 不提供默认返回true的真实处理器；前端回跳和交易异步不是本后台推送协议。
    public static int run(String[] arguments) {
        System.out.println("此类供项目控制器调用；离线演示：bin/run.sh BindCardAsynDemo");
        return 0;
    }
    public static void main(String[] arguments) { System.exit(run(arguments)); }
}
