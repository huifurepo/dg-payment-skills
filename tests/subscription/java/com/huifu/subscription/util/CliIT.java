package com.huifu.subscription.util;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import static org.junit.jupiter.api.Assertions.*;
import java.nio.file.*;
import java.io.File;
import java.util.*;
import java.util.concurrent.TimeUnit;

class CliIT {
    @TempDir Path temp;
    Map<String,Object> run(String... args) throws Exception {
        String java=Paths.get(System.getProperty("java.home"),"bin",WireIT.isWindows()?"java.exe":"java").toString();
        Path artifact=Paths.get(System.getProperty("subscription.artifact","target/java-subscription-pay-1.0.0.jar")).toAbsolutePath();
        List<String> command=new ArrayList<>(Arrays.asList(java,"-jar",artifact.toString()));command.addAll(Arrays.asList(args));
        Path log=Files.createTempFile(temp,"cli-",".log");
        ProcessBuilder builder=new ProcessBuilder(command).directory(temp.toFile()).redirectErrorStream(true).redirectOutput(log.toFile());
        for(String key:Arrays.asList("PRI_KEY","SYS_PUB_KEY","appId","projectNo","templateId","huifuId","host"))builder.environment().remove(key);
        Process process=builder.start();if(!process.waitFor(60,TimeUnit.SECONDS)){process.destroyForcibly();fail("CLI timeout");}
        return JsonUtil.map("exit",process.exitValue(),"output",JsonUtil.utf8(Files.readAllBytes(log)));
    }
    @Test void everyDirectDemoAndListRunsFromThePackagedJar() throws Exception {
        for(String name:Arrays.asList("SubscriptionOpenDemo","SubscriptionQueryDemo","MultiperiodQueryDemo","BillQueryDemo","SubscriptionStopDemo","BillStopDemo","RefundDemo","RefundQueryDemo","SmsSendRecordDemo")) {
            Map<String,Object> result=run(name);assertEquals(0,result.get("exit"),result.toString());assertTrue(JsonUtil.string(result.get("output")).contains("签验：已通过"));
        }
        for(String name:Arrays.asList("BindCardAsynDemo","BillReleaseAsynDemo","DeductionAsynDemo","RefundAsynDemo","IcsRefundAsynDemo")) {
            Map<String,Object> result=run(name);assertEquals(0,result.get("exit"));assertTrue(JsonUtil.string(result.get("output")).contains("RECV_ORD_ID_"));
            for(String scenario:Arrays.asList("invalid-signature","business-failed")) {
                result=run(name,"--scenario",scenario);assertNotEquals(0,result.get("exit"));assertFalse(JsonUtil.string(result.get("output")).contains("RECV_ORD_ID_"));
            }
        }
        assertEquals(0,run("--list").get("exit"));assertEquals(0,run("BillQueryDemo","--list").get("exit"));
        assertEquals(0,run("CommonAsynDemo").get("exit"));
    }
    @Test void eachDemoHasItsOwnMainAndRunsWithoutLauncher() throws Exception {
        String java=Paths.get(System.getProperty("java.home"),"bin",WireIT.isWindows()?"java.exe":"java").toString();
        Path artifact=Paths.get(System.getProperty("subscription.artifact","target/java-subscription-pay-1.0.0.jar")).toAbsolutePath();
        String cp=artifact.toString()+File.pathSeparator+artifact.getParent().resolve("lib/*");
        for(String name:Arrays.asList("SubscriptionOpenDemo","SubscriptionQueryDemo","MultiperiodQueryDemo","BillQueryDemo","SubscriptionStopDemo","BillStopDemo","RefundDemo","RefundQueryDemo","SmsSendRecordDemo","BindCardAsynDemo","BillReleaseAsynDemo","DeductionAsynDemo","RefundAsynDemo","IcsRefundAsynDemo","CommonAsynDemo")) {
            Class.forName("com.huifu.subscription.demo."+name).getMethod("main",String[].class);
            Path log=Files.createTempFile(temp,"main-",".log");
            ProcessBuilder builder=new ProcessBuilder(java,"-cp",cp,"com.huifu.subscription.demo."+name).directory(temp.toFile()).redirectErrorStream(true).redirectOutput(log.toFile());
            for(String key:Arrays.asList("PRI_KEY","SYS_PUB_KEY","appId","projectNo","templateId","huifuId","host"))builder.environment().remove(key);
            Process process=builder.start();assertTrue(process.waitFor(60,TimeUnit.SECONDS));
            assertEquals(0,process.exitValue(),name+": "+JsonUtil.utf8(Files.readAllBytes(log)));
        }
    }
    @Test void liveRequiresActualConfigurationAndExplicitRequest() throws Exception {
        for(String[] args:new String[][]{{"BillQueryDemo","--live"},{"BillQueryDemo","--request","missing.json"},{"BillQueryDemo","--scenario","bad"},{"BindCardAsynDemo","--live"},{"flow"}}) {
            Map<String,Object> result=run(args);assertNotEquals(0,result.get("exit"));assertFalse(JsonUtil.string(result.get("output")).contains("签验：已通过"));
        }
        Path file=temp.resolve("request_data.json");Files.write(file,JsonUtil.utf8("{\"data\":{}}"));
        Map<String,Object> result=run("BillQueryDemo","--live","--request",file.toString());
        assertNotEquals(0,result.get("exit"));assertFalse(JsonUtil.string(result.get("output")).contains("签验：已通过"));
    }
}
