package com.huifu.subscription.util;

import org.junit.jupiter.api.*;
import static org.junit.jupiter.api.Assertions.*;
import java.util.*;
import java.security.*;
import javax.crypto.Cipher;

class ProtocolTest {
    static FixtureUtil demo;
    @BeforeAll static void prepare() { demo=new FixtureUtil(); }
    @Test void allNineMethodsSendBothHeaders() throws Exception {
        assertEquals(9,ContractUtil.outbound().size()); demo.transport.requests.clear();
        for(String slug:ContractUtil.slugs())assertNotEquals(15L,ContractUtil.get(slug).get("number"));
        for(String slug:ContractUtil.outbound()) {
            assertEquals("00000000",demo.invoke(slug).get("resp_code"),slug);
            Map<String,Object> sent=last(),headers=JsonUtil.object(sent.get("headers")),envelope=JsonUtil.object(JsonUtil.parse(JsonUtil.string(sent.get("body"))));
            assertEquals(ContractUtil.path(slug),sent.get("path")); assertEquals("hfss/1.0.0",headers.get(RequestHeaderUtil.SOURCE));
            assertEquals("DEMO-SYSTEM",headers.get(RequestHeaderUtil.HUIFU_ID)); assertEquals(envelope.get("sys_id"),headers.get(RequestHeaderUtil.HUIFU_ID));
            for(String h:Arrays.asList(RequestHeaderUtil.SOURCE,RequestHeaderUtil.HUIFU_ID)) { assertFalse(envelope.containsKey(h)); assertFalse(JsonUtil.object(envelope.get("data")).containsKey(h)); }
        }
        assertEquals(9,demo.transport.requests.size());
    }
    private static Map<String,Object> last() { return demo.transport.requests.get(demo.transport.requests.size()-1); }
    @Test void sourcePriorityAndUnsafeValues() {
        assertEquals("hfss/1.0.0",ConfigUtil.source(null));
        assertEquals("explicit/2 combo/1",ConfigUtil.source("explicit/2 combo/1"));
        for(String bad:Arrays.asList(""," leading","trailing ","中","a\nb","a\rb","a\tb"))assertThrows(IllegalArgumentException.class,()->ConfigUtil.source(bad));
    }
    @Test void sysIdExactAndSignatureUnchanged() throws Exception {
        demo.invoke("subscription-query"); Map<String,Object> before=JsonUtil.object(JsonUtil.parse(JsonUtil.string(last().get("body"))));
        for(String sys:Arrays.asList("0","00042-Ab_C",String.join("",Collections.nCopies(32,"A")))) {
            new SubscriptionClientUtil(new ConfigUtil(sys,demo.merchant.getPrivate(),demo.platform.getPublic(),"OTHER-PRODUCT","override/1"),demo.transport).querySubscription(FixtureUtil.sample("subscription-query","request"));
            Map<String,Object> envelope=JsonUtil.object(JsonUtil.parse(JsonUtil.string(last().get("body"))));
            assertEquals(sys,envelope.get("sys_id")); assertEquals(sys,JsonUtil.object(last().get("headers")).get(RequestHeaderUtil.HUIFU_ID));
            assertEquals(before.get("data"),envelope.get("data")); assertEquals(before.get("sign"),envelope.get("sign"));
        }
        for(String bad:Arrays.asList("",String.join("",Collections.nCopies(33,"A"))," a","a ","a\r\nX: 1","系统","\u007f"))assertThrows(IllegalArgumentException.class,()->new ConfigUtil(bad,demo.merchant.getPrivate(),demo.platform.getPublic()));
    }
    @Test void invalidHeadersRejectedBeforeAnyIo() throws Exception {
        MockTransportUtil mock=new MockTransportUtil((p,b)->{ fail("Invalid headers reached responder"); return ""; });
        Map<String,String> good=RequestHeaderUtil.create(demo.config,JsonUtil.map("sys_id","DEMO-SYSTEM"));
        List<Map<String,String>> bads=new ArrayList<>();
        for(String header:Arrays.asList(RequestHeaderUtil.SOURCE,RequestHeaderUtil.HUIFU_ID)) {
            Map<String,String> absent=new LinkedHashMap<>(good); absent.remove(header); bads.add(absent);
            Map<String,String> duplicate=new LinkedHashMap<>(good); duplicate.put(header.toUpperCase(Locale.ROOT),"duplicate"); bads.add(duplicate);
            for(String value:Arrays.asList(null,"","sys\r\nX: 1","中"," leading")) { Map<String,String> m=new LinkedHashMap<>(good); m.put(header,value); bads.add(m); }
        }
        Map<String,String> mismatch=new LinkedHashMap<>(good); mismatch.put(RequestHeaderUtil.HUIFU_ID,"OTHER"); bads.add(mismatch);
        try(HttpUtil https=new HttpUtil("https://127.0.0.1:1")) {
            for(TransportUtil transport:Arrays.asList(mock,https)) {
                for(Map<String,String> bad:bads)assertThrows(IllegalArgumentException.class,()->transport.post(ContractUtil.path("subscription-query"),"{\"sys_id\":\"DEMO-SYSTEM\"}",bad));
                for(String body:Arrays.asList("{}","{\"data\":{\"sys_id\":\"DEMO-SYSTEM\"}}","{\"sys_id\":0}","{\"sys_id\":null}"))assertThrows(IllegalArgumentException.class,()->transport.post(ContractUtil.path("subscription-query"),body,good));
            }
        }
        assertEquals(0,mock.requests.size()); Map<String,String> mixed=new LinkedHashMap<>();
        mixed.put("Content-Type",RequestHeaderUtil.CONTENT_TYPE); mixed.put("JPT-X-SKILL-SOURCE","hfss/1.0.0"); mixed.put("JPT-X-SKILL-HUIFU_ID","0");
        assertEquals(mixed,RequestHeaderUtil.validate(mixed,"{\"sys_id\":\"0\"}"));
    }
    @Test void canonicalRejectsAmbiguitiesAndPreservesTypes() {
        assertEquals("{\"v\":[null,{},[]],\"😀\":2,\"\ue000\":1}",JsonUtil.canonical(JsonUtil.parse("{\"😀\":2,\"\ue000\":1,\"n\":null,\"v\":[null,{},[]]}")));
        for(String raw:Arrays.asList("{\"a\":1,\"a\":2}","1.00","1e1","-0","9223372036854775808","-9223372036854775809","NaN","{}\u0000","{}\u000b","{\"k\":\"\\ud800\"}",String.join("",Collections.nCopies(66,"["))+"0"+String.join("",Collections.nCopies(66,"]"))))assertThrows(IllegalArgumentException.class,()->JsonUtil.parse(raw),raw);
        assertEquals(Long.MAX_VALUE,JsonUtil.parse("9223372036854775807")); assertEquals(Long.MIN_VALUE,JsonUtil.parse("-9223372036854775808"));
        assertEquals("[true,false,0]",JsonUtil.canonical(Arrays.asList(true,false,0)));
        assertThrows(IllegalArgumentException.class,()->JsonUtil.canonical(1.0)); assertThrows(IllegalArgumentException.class,()->JsonUtil.utf8(new byte[]{(byte)0xc3,0x28}));
        assertThrows(IllegalArgumentException.class,()->JsonUtil.canonical(Collections.singletonMap(1,"number key")));
    }
    @Test void fiveOriginalFastjsonVectors() {
        List<?> vectors=JsonUtil.array(JsonUtil.resource("crypto_vectors_data.json")); assertEquals(5,vectors.size());
        for(Object v:vectors) { Map<String,Object> vector=JsonUtil.object(v); assertArrayEquals(JsonUtil.utf8(JsonUtil.string(vector.get("canonical"))),JsonUtil.utf8(JsonUtil.canonical(JsonUtil.parse(JsonUtil.string(vector.get("input")))))); }
    }
    private static String pem(String label, String encoded) {
        return String.format("-----BEGIN %1$s-----\n%2$s\n-----END %1$s-----", label, encoded);
    }
    @Test void rsaPemDerTamperAndCipherLimits() throws Exception {
        String pri=Base64.getEncoder().encodeToString(demo.merchant.getPrivate().getEncoded()),pub=Base64.getEncoder().encodeToString(demo.merchant.getPublic().getEncoded());
        PrivateKey privateKey=RsaUtil.privateKey(pri); PublicKey publicKey=RsaUtil.publicKey(pem("PUBLIC KEY", pub));
        assertArrayEquals(privateKey.getEncoded(),RsaUtil.privateKey(pem("PRIVATE KEY", pri)).getEncoded());
        String sig=RsaUtil.sign("中文+/%",privateKey); assertTrue(RsaUtil.verify("中文+/%",sig,publicKey)); assertFalse(RsaUtil.verify("changed",sig,publicKey)); assertFalse(RsaUtil.verify("中文+/%","bad",publicKey));
        String encrypted=RsaUtil.encrypt("synthetic 中文",publicKey); Cipher c=Cipher.getInstance("RSA/ECB/PKCS1Padding"); c.init(Cipher.DECRYPT_MODE,privateKey);
        assertEquals("synthetic 中文",JsonUtil.utf8(c.doFinal(RsaUtil.base64(encrypted)))); RsaUtil.validateCiphertext(encrypted,publicKey);
        for(String plain:Arrays.asList("",String.join("",Collections.nCopies(65,"x")),String.join("",Collections.nCopies(64,"😀"))))assertThrows(IllegalArgumentException.class,()->RsaUtil.encrypt(plain,publicKey));
        assertThrows(IllegalArgumentException.class,()->RsaUtil.validateCiphertext("plaintext",publicKey));
        assertThrows(IllegalArgumentException.class,()->RsaUtil.privateKey("invalid")); assertThrows(IllegalArgumentException.class,()->RsaUtil.publicKey(pri));
    }
    @Test void allDocumentDirectionsAndRequiredFields() {
        int count=0;
        for(String slug:ContractUtil.slugs()) {
            Set<String> directions=new HashSet<>(); for(Object f:JsonUtil.array(ContractUtil.get(slug).get("fields"))) { directions.add(JsonUtil.string(JsonUtil.object(f).get("direction"))); count++; }
            for(String direction:directions)ContractUtil.validate(slug,direction,FixtureUtil.sample(slug,direction));
        }
        assertEquals(294,count); assertTrue(ContractUtil.errors("22000004").size()>1);
        ContractUtil.validate("subscription-query","response",JsonUtil.map("resp_code","22000004","resp_desc","failure"));
        assertDoesNotThrow(()->ContractUtil.validate("subscription-query","response",JsonUtil.map("resp_desc","missing code")));
    }
    @Test void datesAmountsEnumsLengthsAndConditions() {
        for(Object[] change:new Object[][]{{"req_seq_id",String.join("",Collections.nCopies(129,"x"))},{"req_date","20260230"},{"org_req_date","20260230"},{"req_date","00000101"}})invalid("subscription-query",change);
        invalid("subscription-open",new Object[]{"req_seq_id",String.join("",Collections.nCopies(33,"x"))});
        for(Object amount:Arrays.asList("0.00","01.00","1.0","1.001","1e2",1.0))invalid("refund",new Object[]{"refund_amt",amount});
        for(String bills:Arrays.asList("one;","one;one",String.join("",Collections.nCopies(2001,"中"))))invalid("subscription-open",new Object[]{"bill_nos",bills});
        Map<String,Object> data=FixtureUtil.sample("subscription-open","request"); data.put("bill_nos",String.join("",Collections.nCopies(2000,"中"))); ContractUtil.validate("subscription-open","request",data);
    }
    private static void invalid(String slug,Object[] change) { Map<String,Object> data=FixtureUtil.sample(slug,"request"); data.put((String)change[0],change[1]); assertThrows(IllegalArgumentException.class,()->ContractUtil.validate(slug,"request",data)); }
    @Test void responseAndNotificationFieldsAreNotStrictlyValidated() {
        for(Object value:Arrays.asList(null,"")) {
            Map<String,Object> d=FixtureUtil.sample("subscription-query","response"); d.put("bind_status",value); d.put("bind_card_mask",value); ContractUtil.validate("subscription-query","response",d);
        }
        Map<String,Object> bill=FixtureUtil.sample("bill-query","response"); bill.put("wait_charge_amt","0.00"); ContractUtil.validate("bill-query","response",bill);
        Map<String,Object> bind=FixtureUtil.sample("notify-bind-card","push"); bind.put("multi_period_info_details",null); ContractUtil.validate("notify-bind-card","push",bind);
    }
    @Test void sensitiveFieldsSmsReceiptAndUnknownFields() throws Exception {
        assertThrows(IllegalArgumentException.class,()->demo.client.openSubscription(FixtureUtil.sample("subscription-open","request"),Collections.singletonMap("cert_no_rsa","secret")));
        assertThrows(IllegalArgumentException.class,()->demo.client.recordSms(FixtureUtil.sample("sms-send-record","request"),"",Collections.emptyMap()));
        Map<String,Object> req=demo.request("subscription-open"); int before=demo.transport.requests.size();
        assertThrows(NoSuchMethodException.class,()->SubscriptionClientUtil.class.getMethod("openSubscription",Map.class,Map.class,Map.class));
        JsonUtil.object(req.get("data")).put("undocumented_field","{}"); assertThrows(IllegalArgumentException.class,()->FixtureUtil.invoke(demo.client,"subscription-open",req));
        JsonUtil.object(req.get("data")).remove("undocumented_field"); req.put("extra_request_option",JsonUtil.map());
        assertThrows(IllegalArgumentException.class,()->FixtureUtil.invoke(demo.client,"subscription-open",req)); assertEquals(before,demo.transport.requests.size());
        req.remove("extra_request_option"); FixtureUtil.invoke(demo.client,"subscription-open",req);
        assertFalse(JsonUtil.string(last().get("body")).contains("SYNTHETIC-NOT-CUSTOMER"));
        JsonUtil.object(req.get("data")).put("bind_card_method","1"); assertThrows(IllegalArgumentException.class,()->FixtureUtil.invoke(demo.client,"subscription-open",req));
    }
    @Test void signatureRequiredButResponseIdentityIsNotEnforced() throws Exception {
        for(String field:Arrays.asList("sign","req_seq_id","bill_no","req_date")) {
            MockTransportUtil t=new MockTransportUtil((path,body)->{
                Map<String,Object> envelope=JsonUtil.object(JsonUtil.parse(demo.respond(path,body))),data=JsonUtil.object(envelope.get("data"));
                if(field.equals("sign")) { envelope.put("sign","bad"); return JsonUtil.canonical(envelope); }
                data.put(field,field.equals("req_date")?"20260230":"OTHER"); return demo.signed(data);
            });
            if(field.equals("sign"))assertThrows(IllegalArgumentException.class,()->new SubscriptionClientUtil(demo.config,t).queryBill(FixtureUtil.sample("bill-query","request")));
            else assertEquals(field.equals("req_date")?"20260230":"OTHER",new SubscriptionClientUtil(demo.config,t).queryBill(FixtureUtil.sample("bill-query","request")).get(field));
        }
    }
}
