package com.huifu.subscription.util;
import com.huifu.subscription.demo.*;
import java.util.Arrays;

/** 运行包选择Demo类名；无业务参数填充，所有业务都在对应Demo文件。 */
public final class DemoLauncherUtil {
    private DemoLauncherUtil() { }
    public static int run(String[] arguments) {
        if (arguments.length == 0 || arguments[0].equals("--list")) {
            System.out.println("SubscriptionOpenDemo, SubscriptionQueryDemo, MultiperiodQueryDemo, BillQueryDemo, SubscriptionStopDemo, BillStopDemo, RefundDemo, RefundQueryDemo, SmsSendRecordDemo, BindCardAsynDemo, BillReleaseAsynDemo, DeductionAsynDemo, RefundAsynDemo, IcsRefundAsynDemo, CommonAsynDemo");
            return arguments.length == 0 ? 1 : 0;
        }
        String[] selected = Arrays.copyOfRange(arguments, 1, arguments.length);
        switch (arguments[0]) {
            case "SubscriptionOpenDemo": return SubscriptionOpenDemo.run(selected);
            case "SubscriptionQueryDemo": return SubscriptionQueryDemo.run(selected);
            case "MultiperiodQueryDemo": return MultiperiodQueryDemo.run(selected);
            case "BillQueryDemo": return BillQueryDemo.run(selected);
            case "SubscriptionStopDemo": return SubscriptionStopDemo.run(selected);
            case "BillStopDemo": return BillStopDemo.run(selected);
            case "RefundDemo": return RefundDemo.run(selected);
            case "RefundQueryDemo": return RefundQueryDemo.run(selected);
            case "SmsSendRecordDemo": return SmsSendRecordDemo.run(selected);
            case "BindCardAsynDemo": return BindCardAsynDemo.run(selected);
            case "BillReleaseAsynDemo": return BillReleaseAsynDemo.run(selected);
            case "DeductionAsynDemo": return DeductionAsynDemo.run(selected);
            case "RefundAsynDemo": return RefundAsynDemo.run(selected);
            case "IcsRefundAsynDemo": return IcsRefundAsynDemo.run(selected);
            case "CommonAsynDemo": return CommonAsynDemo.run(selected);
            default: System.err.println("未知Demo类名，请使用--list"); return 1;
        }
    }
    public static void main(String[] arguments) { System.exit(run(arguments)); }
}
