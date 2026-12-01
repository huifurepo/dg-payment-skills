package com.huifu.subscription.util;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;
import static org.junit.jupiter.api.Assertions.*;
import java.nio.file.Paths;
import java.util.*;
import java.util.stream.Stream;
import java.util.concurrent.TimeUnit;

class DemoTest {
    static Stream<Map<String,Object>> scenarios() {
        List<?> rows=JsonUtil.array(JsonUtil.object(JsonUtil.resource("scenario_data.json")).get("cases"));
        assertEquals(23,rows.size());return rows.stream().map(JsonUtil::object);
    }
    static Map<String,Object> call(Map<String,Object> row,DemoUtil example) throws Exception {
        StringBuilder method=new StringBuilder("scenario");
        for(String part:JsonUtil.string(row.get("scenario")).split("-"))method.append(Character.toUpperCase(part.charAt(0))).append(part.substring(1));
        return JsonUtil.object(Class.forName("com.huifu.subscription.demo."+row.get("class"))
            .getMethod(method.toString(),DemoUtil.class).invoke(null,example));
    }
    @ParameterizedTest @MethodSource("scenarios")
    void explicitApiScenariosAndPermissiveResponses(Map<String,Object> row) throws Exception {
        try(DemoUtil example=new DemoUtil()) {
            Map<String,Object> response=call(row,example);
            assertEquals(1,example.mock.requests.size());
            Map<String,Object> request=example.mock.requests.get(0);
            String body=JsonUtil.string(request.get("body"));
            Map<String,Object> envelope=JsonUtil.object(JsonUtil.parse(body));
            Map<String,Object> headers=JsonUtil.object(request.get("headers"));
            assertEquals(envelope.get("sys_id"),headers.get("jpt-x-skill-huifu_id"));
            assertEquals("hfss/1.0.0",headers.get("jpt-x-skill-source"));
            assertFalse(body.contains("SYNTHETIC-"));
            for(Map.Entry<String,Object> field:JsonUtil.object(row.get("request_fields")).entrySet())assertEquals(field.getValue(),JsonUtil.object(envelope.get("data")).get(field.getKey()));
            for(Map.Entry<String,Object> field:JsonUtil.object(row.get("response_fields")).entrySet())assertEquals(field.getValue(),response.get(field.getKey()));
            for(Map<String,Object> override:Arrays.asList(JsonUtil.map(),JsonUtil.map("resp_code","00000000","status",Collections.emptyList(),"trans_stat",9,"bind_status",JsonUtil.map(),"agreement_url",false,"new_field",true))) {
                example.responseOverride=override;assertEquals(JsonUtil.canonical(override),JsonUtil.canonical(call(row,example)));
            }
        }
    }
    @Test void originalConfigurationNamesAndNoSyntheticLiveDefaults() throws Exception {
        FixtureUtil fixture=new FixtureUtil();
        String java=Paths.get(System.getProperty("java.home"),"bin",WireIT.isWindows()?"java.exe":"java").toString();
        String cp=System.getProperty("surefire.test.class.path",System.getProperty("java.class.path"));
        ProcessBuilder builder=new ProcessBuilder(java,"-cp",cp,ConfigProbeUtil.class.getName(),
            "{ \"msg_type\":\"BindCard\", \"project_no\":\"REAL-PROJECT\", \"literal\":\"+/%20中文\" }",
            RsaUtil.sign("{ \"msg_type\":\"BindCard\", \"project_no\":\"REAL-PROJECT\", \"literal\":\"+/%20中文\" }",fixture.platform.getPrivate())).redirectErrorStream(true);
        Map<String,String> env=builder.environment();
        env.put("PRI_KEY",Base64.getEncoder().encodeToString(fixture.merchant.getPrivate().getEncoded()));
        env.put("SYS_PUB_KEY",Base64.getEncoder().encodeToString(fixture.platform.getPublic().getEncoded()));
        env.put("appId","ORIGINAL-APP");env.put("projectNo","REAL-PROJECT");env.put("templateId","REAL-TEMPLATE");
        env.put("huifuId","REAL-MERCHANT");env.put("host","localhost:9443");
        Process process=builder.start();String output=JsonUtil.utf8(JsonUtil.readLimited(process.getInputStream(),65536));
        assertTrue(process.waitFor(30,TimeUnit.SECONDS));assertEquals(0,process.exitValue(),output);
        assertEquals(JsonUtil.map("appId","ORIGINAL-APP","projectNo","REAL-PROJECT","templateId","REAL-TEMPLATE","huifuId","REAL-MERCHANT","url","https://localhost:9443"),JsonUtil.parse(output));
        ConfigUtil config=new ConfigUtil("ORIGINAL-APP",fixture.merchant.getPrivate(),fixture.platform.getPublic(),null,null,"REAL-PROJECT","REAL-TEMPLATE","REAL-MERCHANT","localhost:9443");
        try(DemoUtil example=new DemoUtil(JsonUtil.map("data",JsonUtil.map()),config,fixture.transport)) {
            assertEquals(JsonUtil.map("project_no","REAL-PROJECT","template_id","REAL-TEMPLATE"),example.business(JsonUtil.map("project_no","MOCK","template_id","MOCK","card_name","MOCK")));
        }
        assertThrows(IllegalArgumentException.class,()->new DemoUtil(JsonUtil.map("data",JsonUtil.map(),"extensions",JsonUtil.map()),config,fixture.transport));
    }
    public static final class ConfigProbeUtil {
        public static void main(String[] args) throws Exception {
            ConfigUtil config=ConfigUtil.fromEnv();
            Map<String,String> form=new HashMap<>();form.put("resp_data",args[0]);form.put("sign",args[1]);
            assertTrue(com.huifu.subscription.demo.CommonAsynDemo.processAsynResult(form,data->true).startsWith("RECV_ORD_ID_"));
            assertThrows(IllegalStateException.class,()->com.huifu.subscription.demo.CommonAsynDemo.processAsynResult(form,data->false));
            form.put("resp_data",args[0]+" ");
            assertThrows(IllegalArgumentException.class,()->com.huifu.subscription.demo.CommonAsynDemo.processAsynResult(form,data->true));
            form.clear();assertThrows(IllegalArgumentException.class,()->com.huifu.subscription.demo.CommonAsynDemo.processAsynResult(form,data->true));
            System.out.println(JsonUtil.canonical(JsonUtil.map("appId",config.appId,"projectNo",config.projectNo,"templateId",config.templateId,"huifuId",config.huifuId,"url",config.baseUrl())));
        }
    }
    @Test void fiveNotificationsVerifyOriginalBytesBeforeBusinessAndAck() throws Exception {
        FixtureUtil fixture=new FixtureUtil();
        for(Object item:JsonUtil.array(JsonUtil.resource("notification_data.json"))) {
            Map<String,Object> row=JsonUtil.object(item);
            Class<?> demo=Class.forName("com.huifu.subscription.demo."+row.get("class"));
            assertTrue(((String)demo.getMethod("runScenario",String.class).invoke(null,"success")).startsWith("RECV_ORD_ID_"));
            for(String scenario:Arrays.asList("business-failed","invalid-signature"))assertThrows(Exception.class,()->demo.getMethod("runScenario",String.class).invoke(null,scenario));
            String raw="{ \"literal\":\"+/%20%2B&中文\", \"amount\":0.00, \"msg_type\":"+JsonUtil.canonical(row.get("type"))+"}";
            String sign=RsaUtil.sign(raw,fixture.platform.getPrivate());
            int[] calls={0};
            AsynNotifyUtil.BusinessHandler business=data->{calls[0]++;assertEquals("0.00",JsonUtil.canonical(data.get("amount")));return true;};
            java.lang.reflect.Method receive=demo.getMethod("receive",String.class,String.class,java.security.PublicKey.class,AsynNotifyUtil.BusinessHandler.class,String.class,String.class);
            assertTrue(((String)receive.invoke(null,raw,sign,fixture.platform.getPublic(),business,"","")).startsWith("RECV_ORD_ID_"));
            assertThrows(Exception.class,()->receive.invoke(null,raw+" ",sign,fixture.platform.getPublic(),business,"",""));
            assertThrows(Exception.class,()->receive.invoke(null,raw,"eA==",fixture.platform.getPublic(),business,"",""));
            assertEquals(1,calls[0]);
            assertThrows(IllegalStateException.class,()->AsynNotifyUtil.handle(raw,sign,fixture.platform.getPublic(),data->false,"",""));
            assertThrows(IllegalStateException.class,()->AsynNotifyUtil.handle(raw,sign,fixture.platform.getPublic(),data->{throw new IllegalStateException("fail");},"",""));
        }
        String raw=JsonUtil.canonical(JsonUtil.map("msg_type","BindCard","project_no","OTHER"));
        assertThrows(IllegalArgumentException.class,()->AsynNotifyUtil.handle(raw,RsaUtil.sign(raw,fixture.platform.getPrivate()),fixture.platform.getPublic(),data->true,"EXPECTED",""));
    }
}
