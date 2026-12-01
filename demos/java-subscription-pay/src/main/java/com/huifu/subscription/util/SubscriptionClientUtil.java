package com.huifu.subscription.util;

import java.io.IOException;
import java.util.*;

public final class SubscriptionClientUtil {
    private final ConfigUtil config;
    private final TransportUtil transport;
    public SubscriptionClientUtil(ConfigUtil config,TransportUtil transport) { this.config=config; this.transport=transport; }
    public Map<String,Object> openSubscription(Map<String,Object> data) throws IOException { return openSubscription(data,Collections.emptyMap()); }
    public Map<String,Object> openSubscription(Map<String,Object> data,Map<String,String> sensitive) throws IOException { return send("subscription-open",data,sensitive); }
    public Map<String,Object> querySubscription(Map<String,Object> data) throws IOException { return send("subscription-query",data); }
    public Map<String,Object> queryMultiperiod(Map<String,Object> data) throws IOException { return send("multiperiod-query",data); }
    public Map<String,Object> queryBill(Map<String,Object> data) throws IOException { return send("bill-query",data); }
    public Map<String,Object> stopSubscription(Map<String,Object> data) throws IOException { return send("subscription-stop",data); }
    public Map<String,Object> stopBill(Map<String,Object> data) throws IOException { return send("bill-stop",data); }
    public Map<String,Object> refund(Map<String,Object> data) throws IOException { return send("refund",data); }
    public Map<String,Object> queryRefund(Map<String,Object> data) throws IOException { return send("refund-query",data); }
    public Map<String,Object> recordSms(Map<String,Object> data,String successfulReceiptId,Map<String,String> sensitive) throws IOException {
        if(successfulReceiptId==null||successfulReceiptId.trim().isEmpty())throw new IllegalArgumentException("Actual successful SMS receipt required");
        return send("sms-send-record",data,sensitive);
    }
    private Map<String,Object> send(String slug,Map<String,Object> data) throws IOException { return send(slug,data,Collections.emptyMap()); }
    private Map<String,Object> send(String slug,Map<String,Object> input,Map<String,String> sensitive) throws IOException {
        // Snapshot the caller's data without dropping null before field validation.
        Map<String,Object> data=new LinkedHashMap<>(input);
        Set<String> rsa=new HashSet<>(slug.equals("subscription-open")?Arrays.asList("cert_no_rsa","mobile_no_rsa","card_no_rsa"):slug.equals("sms-send-record")?Collections.singletonList("user_mobile_rsa"):Collections.emptyList());
        for(Map.Entry<String,String> e:sensitive.entrySet()) {
            if(!rsa.contains(e.getKey())||data.containsKey(e.getKey()))throw new IllegalArgumentException("Invalid/conflicting sensitive field");
            data.put(e.getKey(),RsaUtil.encrypt(e.getValue(),config.SYS_PUB_KEY));
        }
        for(String key:rsa)if(data.containsKey(key))RsaUtil.validateCiphertext(JsonUtil.string(data.get(key)),config.SYS_PUB_KEY);
        ContractUtil.validate(slug,"request",data);
        // Freeze business bytes once, so signing and sending see the identical snapshot.
        String canonical=JsonUtil.canonical(data); data=JsonUtil.object(JsonUtil.parse(canonical));
        String sign=RsaUtil.sign(canonical,config.PRI_KEY); if(sign.length()>512)throw new IllegalArgumentException("Signature exceeds documented limit");
        Map<String,Object> envelope=JsonUtil.map("sys_id",config.appId,"data",data,"sign",sign);
        if(config.productId!=null)envelope.put("product_id",config.productId);
        Map<String,Object> response=JsonUtil.object(JsonUtil.parseResponse(transport.post(ContractUtil.path(slug),JsonUtil.canonical(envelope),RequestHeaderUtil.create(config,envelope))));
        Map<String,Object> result=JsonUtil.object(response.get("data"));
        if(!RsaUtil.verify(JsonUtil.canonical(result),JsonUtil.string(response.get("sign")),config.SYS_PUB_KEY))throw new IllegalArgumentException("Response signature invalid: SHA256WithRSA over canonical data; check platform public key/environment and unmodified response. Response is untrusted.");
        return result;
    }
}
