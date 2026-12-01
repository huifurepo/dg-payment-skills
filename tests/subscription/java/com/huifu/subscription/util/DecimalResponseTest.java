package com.huifu.subscription.util;

import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;
import java.util.*;
import java.security.PublicKey;

class DecimalResponseTest {
    static FixtureUtil demo;
    static Map<String,Object> fixture;
    @BeforeAll static void setup() { demo=new FixtureUtil(); fixture=JsonUtil.object(JsonUtil.resource("decimal_response_vectors_data.json")); }
    Map<String,Object> call(String wire,ConfigUtil config) throws Exception {
        return new SubscriptionClientUtil(config,new MockTransportUtil((path,body)->wire)).queryBill(FixtureUtil.sample("bill-query","request"));
    }
    @Test void originalJavaSignedVectors() {
        PublicKey key=RsaUtil.publicKey(JsonUtil.string(fixture.get("public_key")));
        for(Object raw:JsonUtil.array(fixture.get("cases"))) {
            Map<String,Object> v=JsonUtil.object(raw); String canonical=JsonUtil.canonical(JsonUtil.parseResponse(JsonUtil.string(v.get("input"))));
            assertEquals(v.get("canonical"),canonical,JsonUtil.string(v.get("name")));
            assertTrue(RsaUtil.verify(canonical,JsonUtil.string(v.get("signature")),key));
            assertFalse(RsaUtil.verify(canonical+"x",JsonUtil.string(v.get("signature")),key));
        }
    }
    @Test void realisticResponseAndTamper() throws Exception {
        Map<String,Object> v=JsonUtil.object(JsonUtil.array(fixture.get("cases")).get(0));
        String raw="{\"data\":"+v.get("input")+",\"sign\":"+JsonUtil.canonical(v.get("signature"))+"}";
        ConfigUtil config=new ConfigUtil("DEMO-SYSTEM",demo.merchant.getPrivate(),RsaUtil.publicKey(JsonUtil.string(fixture.get("public_key"))),null,null);
        Map<String,Object> result=call(raw,config);
        assertEquals("0.01",JsonUtil.canonical(result.get("bill_amt"))); assertEquals("0.01",JsonUtil.canonical(result.get("charge_amt")));
        assertEquals("0.00",JsonUtil.canonical(result.get("wait_charge_amt"))); assertEquals("0.00",result.get("knock_off_amt")); assertEquals("REFUND",result.get("status"));
        for(String altered:Arrays.asList(raw.replace("\"bill_amt\":0.01","\"bill_amt\":0.02"),raw.replace("\"bill_amt\":0.01","\"bill_amt\":0.001"),raw.replace("\"wait_charge_amt\":0.00","\"wait_charge_amt\":0.0"),raw.replace("\"knock_off_amt\":\"0.00\"","\"knock_off_amt\":\"0.01\"")))
            assertTrue(assertThrows(IllegalArgumentException.class,()->call(altered,config)).getMessage().contains("Response signature invalid"));
        assertTrue(assertThrows(IllegalArgumentException.class,()->call(raw,demo.config)).getMessage().contains("Response signature invalid"));
    }
    @Test void queryBillPreservesWaitAmountFromEachSignedResponse() throws Exception {
        for (String amountField : Arrays.asList(",\"wait_charge_amt\":\"7.35\"", ",\"wait_charge_amt\":\"0.00\"", ",\"wait_charge_amt\":null", "")) {
            String data = "{\"resp_code\":\"00000000\",\"bill_no\":\"DEMO-BILL\"" + amountField + "}";
            Map<String, Object> expected = JsonUtil.object(JsonUtil.parseResponse(data));
            String signature = RsaUtil.sign(JsonUtil.canonical(expected), demo.platform.getPrivate());
            String wire = "{\"data\":" + data + ",\"sign\":" + JsonUtil.canonical(signature) + "}";
            assertEquals(expected, call(wire, demo.config));
        }
    }
    @Test void signedResponseTypesArePreserved() throws Exception {
        Map<String,Object> data=FixtureUtil.sample("bill-query","response");data.put("charge_amt",0L);
        for(String value:Arrays.asList("0.00","1.0","1.2300","99999999999.99","0.001","-0.01","100000000000.00")) {
            data.put("bill_amt",new DecimalNumberUtil(value));Map<String,Object> result=call(demo.signed(data),demo.config);
            assertEquals(value,JsonUtil.canonical(result.get("bill_amt")));assertEquals(0L,result.get("charge_amt"));
        }
        for(Map<String,Object> partial:Arrays.asList(JsonUtil.map(),JsonUtil.map("contact_name",null,"req_date","not-a-date","bill_no",123L,"status",Collections.emptyList(),"bill_amt",true,"extra",Collections.singletonList("x")))) {
            Map<String,Object> result=call(demo.signed(partial),demo.config);
            assertEquals(JsonUtil.canonical(partial),JsonUtil.canonical(result));ContractUtil.validate("bill-query","response",result);
        }
    }
    @Test void strictRequestsAndAmbiguousJson() {
        for(String raw:Arrays.asList("1e-2","-0","-0.00","NaN","Infinity","01.00","1.","{\"x\":0.01,\"x\":0.02}",String.join("",Collections.nCopies(127,"1"))+".00","9223372036854775808"))
            assertThrows(IllegalArgumentException.class,()->JsonUtil.parseResponse(raw),raw);
        assertThrows(IllegalArgumentException.class,()->JsonUtil.parse("{\"bill_amt\":0.01}"));
        assertThrows(IllegalArgumentException.class,()->JsonUtil.canonical(0.01));
        Map<String,Object> request=FixtureUtil.sample("refund","request");request.put("refund_amt",new DecimalNumberUtil("0.01"));
        assertThrows(IllegalArgumentException.class,()->ContractUtil.validate("refund","request",request));
    }
    @Test void nestedValuesArePreserved() throws Exception {
        Map<String,Object> child=JsonUtil.map("bill_amt",new DecimalNumberUtil("1.200"),"bill_no",123L);
        Map<String,Object> data=JsonUtil.map("multi_period_total_amt",new DecimalNumberUtil("1.20"),"multi_period_info_details",Collections.singletonList(child),"knock_off_amt",new DecimalNumberUtil("0.00"));
        assertEquals(JsonUtil.canonical(data),JsonUtil.canonical(call(demo.signed(data),demo.config)));
        Map<String,Object> request=FixtureUtil.sample("subscription-open","request");request.put("alias_labels","old");
        assertThrows(IllegalArgumentException.class,()->ContractUtil.validate("subscription-open","request",request));
    }
}
