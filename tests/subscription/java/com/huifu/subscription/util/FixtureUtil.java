package com.huifu.subscription.util;

import java.io.IOException;
import java.security.KeyPair;
import java.util.*;

/** 仅供维护回归测试的合成夹具；不随Demo交付。 */
public final class FixtureUtil {
    public final KeyPair merchant=RsaUtil.generate(), platform=RsaUtil.generate();
    public final MockTransportUtil transport=new MockTransportUtil(this::respond);
    public final ConfigUtil config;
    public final SubscriptionClientUtil client;
    public FixtureUtil() { this(null); }
    public FixtureUtil(String source) { config=new ConfigUtil("DEMO-SYSTEM",merchant.getPrivate(),platform.getPublic(),null,source); client=new SubscriptionClientUtil(config,transport); }
    public static Map<String,Object> sample(String slug,String direction) {
        Map<String,Object> values=JsonUtil.map("req_seq_id","DEMO0001","req_date","20261108","org_req_seq_id","DEMO-ORIGINAL",
            "refund_seq_id","DEMO-REFUND","project_no","DEMO-PROJECT","user_no","DEMO-USER","multi_period_no","DEMO-CONTRACT",
            "bill_no","DEMO-BILL","template_id","DEMO-TEMPLATE","resp_code","00000000",
            "bind_status",slug.equals("multiperiod-query")?"Y":"S","trans_stat","S",
            "status",slug.equals("sms-send-record")?"S":"WAIT_CHARGE","pay_status","S","msg_type",ContractUtil.get(slug).get("msg_type"),
            "card_name","离线演示","bank_id","00000000","sms_notification_type","2","size","00000001",
            "multi_period_status","PROCESS","hf_req_id","DEMO-ICS-REFUND",
            "org_hf_req_id","DEMO-PAYMENT","ticket_id","DEMO-TICKET","msg_body","离线扣费预通知 1.00元");
        Map<String,Object> data=new LinkedHashMap<>();
        for(Object entry:JsonUtil.array(ContractUtil.get(slug).get("fields"))) {
            Map<String,Object> f=JsonUtil.object(entry);
            if(!direction.equals(f.get("direction"))||JsonUtil.string(f.get("path")).contains("[].")||!Arrays.asList("必填","Y").contains(f.get("required")))continue;
            String name=JsonUtil.string(f.get("name"));
            if("array".equals(f.get("container")))data.put(name,new ArrayList<>());
            else if(values.containsKey(name))data.put(name,values.get(name));
            else if(name.contains("amt"))data.put(name,"1.00");
            else if(JsonUtil.string(f.get("description")).contains("yyyyMMdd")||name.equals("send_time"))data.put(name,Objects.equals(f.get("length"),14L)?"20261108120000":"20261108");
            else { String value="DEMO"; if(Boolean.TRUE.equals(f.get("fixed"))) { char[] chars=new char[((Number)f.get("length")).intValue()]; Arrays.fill(chars,'1'); value=new String(chars); } data.put(name,value); }
        }
        return data;
    }
    public String respond(String path,String body) {
        Map<String,Object> request=JsonUtil.object(JsonUtil.parse(body)), data=JsonUtil.object(request.get("data"));
        if(!RsaUtil.verify(JsonUtil.canonical(data),JsonUtil.string(request.get("sign")),merchant.getPublic()))throw new IllegalArgumentException("Mock rejected signature");
        String slug=null; for(String s:ContractUtil.outbound())if(ContractUtil.path(s).equals(path))slug=s;
        if(slug==null)throw new IllegalArgumentException("Unknown mock path");
        Map<String,Object> response=sample(slug,"response");
        for(String key:Arrays.asList("req_date","req_seq_id","project_no","multi_period_no","bill_no","template_id","refund_amt"))if(response.containsKey(key)&&data.containsKey(key))response.put(key,data.get(key));
        return signed(response);
    }
    public String signed(Map<String,Object> data) { return JsonUtil.canonical(JsonUtil.map("data",data,"sign",RsaUtil.sign(JsonUtil.canonical(data),platform.getPrivate()))); }
    public Map<String,Object> request(String slug) {
        Map<String,Object> data=sample(slug,"request"), sensitive=new LinkedHashMap<>();
        for(String name:Arrays.asList("cert_no_rsa","mobile_no_rsa","card_no_rsa","user_mobile_rsa"))if(data.containsKey(name)) { data.remove(name); sensitive.put(name,"SYNTHETIC-NOT-CUSTOMER"); }
        Map<String,Object> result=JsonUtil.map("data",data);
        if(!sensitive.isEmpty())result.put("sensitive",sensitive);
        if(slug.equals("sms-send-record"))result.put("successful_receipt_id","MOCK-SENT-RECEIPT");
        return result;
    }
    public Map<String,Object> invoke(String slug) throws IOException { return invoke(client,slug,request(slug)); }
    /** Dispatch to the nine named client methods; receipt references never become wire data. */
    public static Map<String,Object> invoke(SubscriptionClientUtil client,String slug,Map<String,Object> request) throws IOException {
        if(!new HashSet<>(Arrays.asList("data","sensitive","successful_receipt_id")).containsAll(request.keySet()))throw new IllegalArgumentException("Unknown request file key");
        Map<String,Object> data=JsonUtil.object(request.get("data"));
        Map<String,String> sensitive=strings(request.get("sensitive"));
        if(!Arrays.asList("subscription-open","sms-send-record").contains(slug)&&!sensitive.isEmpty())throw new IllegalArgumentException("Unexpected sensitive input");
        switch(slug) {
            case "subscription-open": return client.openSubscription(data,sensitive);
            case "subscription-query": return client.querySubscription(data);
            case "multiperiod-query": return client.queryMultiperiod(data);
            case "bill-query": return client.queryBill(data);
            case "subscription-stop": return client.stopSubscription(data);
            case "bill-stop": return client.stopBill(data);
            case "refund": return client.refund(data);
            case "refund-query": return client.queryRefund(data);
            case "sms-send-record": return client.recordSms(data,request.containsKey("successful_receipt_id")?JsonUtil.string(request.get("successful_receipt_id")):"",sensitive);
            default: throw new IllegalArgumentException("Unknown outbound operation");
        }
    }
    private static Map<String,String> strings(Object value) {
        Map<String,String> result=new LinkedHashMap<>(); if(value!=null)for(Map.Entry<String,Object> e:JsonUtil.object(value).entrySet())result.put(e.getKey(),JsonUtil.string(e.getValue())); return result;
    }
}
