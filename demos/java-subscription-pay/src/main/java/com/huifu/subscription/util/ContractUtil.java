package com.huifu.subscription.util;

import java.net.URI;
import java.time.*;
import java.time.format.*;
import java.util.*;

/** Generated Word contracts are data, including differing per-direction constraints. */
public final class ContractUtil {
    private static final Map<String,Object> PAYLOAD=JsonUtil.object(JsonUtil.resource("api_data/api_contract_data.json"));
    private static final Map<String,Object> ALL=JsonUtil.object(PAYLOAD.get("contracts"));
    private ContractUtil() { }
    public static Map<String,Object> get(String slug) {
        if(!ALL.containsKey(slug))throw new IllegalArgumentException("Unknown operation");
        // Callers cannot modify the singleton contract used by validation.
        return JsonUtil.object(JsonUtil.parse(JsonUtil.canonical(ALL.get(slug))));
    }
    public static Set<String> slugs() { return Collections.unmodifiableSet(ALL.keySet()); }
    public static List<String> outbound() {
        List<String> out=new ArrayList<>(); for(String s:ALL.keySet())if(JsonUtil.object(ALL.get(s)).get("method")!=null)out.add(s); return out;
    }
    public static String path(String slug) { return JsonUtil.string(get(slug).get("uri")); }
    public static List<String> errors(String code) {
        List<String> result=new ArrayList<>();
        for(Object value:JsonUtil.array(PAYLOAD.get("errors"))) { Map<String,Object> row=JsonUtil.object(value); if(code.equals(row.get("code")))result.add(JsonUtil.string(row.get("description"))); }
        return result;
    }
    public static void validate(String slug,String direction,Map<String,Object> data) {
        if(!direction.equals("request"))return; // Only outbound request fields are schema-validated.
        if(data==null)throw new IllegalArgumentException("Business object required");
        JsonUtil.canonical(data);
        Set<String> allowed=new HashSet<>(); int count=0;
        for(Object value:JsonUtil.array(get(slug).get("fields"))) {
            Map<String,Object> f=JsonUtil.object(value); if(!direction.equals(f.get("direction")))continue; count++;
            String path=JsonUtil.string(f.get("path")); int dot=path.indexOf("[].");
            if(dot>=0) {
                Object items=data.get(path.substring(0,dot));
                if(items instanceof List)for(Object item:(List<?>)items)field(f,JsonUtil.object(item),path.substring(dot+3),true);
            } else { allowed.add(path); field(f,data,path,true); }
        }
        if(count==0)throw new IllegalArgumentException("Unknown contract direction");
        if(!allowed.containsAll(data.keySet()))throw new IllegalArgumentException("Unknown request field");
        choice(data,"bind_card_method","1","2"); choice(data,"deduction_first_force","Y"); choice(data,"dc_type","C","D","S");
        choice(data,"sms_notification_type","1","2");
        if("1".equals(data.get("bind_card_method"))&&!present(data.get("card_no_rsa")))throw new IllegalArgumentException("Card number required for method 1");
        if(data.containsKey("bill_nos")) {
            String s=JsonUtil.string(data.get("bill_nos")); String[] parts=s.split(";",-1);
            if(s.codePointCount(0,s.length())>2000||Arrays.asList(parts).contains("")||new HashSet<>(Arrays.asList(parts)).size()!=parts.length)throw new IllegalArgumentException("Invalid bill_nos");
        }
        if(slug.equals("sms-send-record")&&!"S".equals(data.get("status")))throw new IllegalArgumentException("Successful SMS receipt required");
        for(String key:Arrays.asList("page_ret_url","custom_notify_url"))if(data.containsKey(key)) {
            String url=JsonUtil.string(data.get(key)); URI uri=URI.create(url);
            if(!Arrays.asList("http","https").contains(uri.getScheme())||uri.getHost()==null||url.matches("(?s).*\\s.*"))throw new IllegalArgumentException("Invalid callback URL");
        }
    }
    static boolean present(Object v) { return v!=null&&!v.equals(""); }
    private static void choice(Map<String,Object> data,String key,String... values) {
        if(data.containsKey(key)&&!Arrays.asList(values).contains(data.get(key)))throw new IllegalArgumentException("Unsupported "+key);
    }
    private static void field(Map<String,Object> f,Map<String,Object> data,String key,boolean required) {
        Object value=data.get(key); boolean mandatory=Arrays.asList("必填","Y").contains(f.get("required"));
        if(required&&mandatory&&!present(value))throw new IllegalArgumentException("Missing "+f.get("path"));
        if(!data.containsKey(key))return;
        String description=JsonUtil.string(f.get("description"));
        if(!mandatory&&description.contains("为空")&&(value==null||"".equals(value)&&!"array".equals(f.get("container"))))return;
        if("array".equals(f.get("container"))) { JsonUtil.array(value); return; }
        String s=JsonUtil.string(value); int length=s.codePointCount(0,s.length()); Object limit=f.get("length");
        if(limit!=null&&(length>((Number)limit).intValue()||Boolean.TRUE.equals(f.get("fixed"))&&length!=((Number)limit).intValue()))throw new IllegalArgumentException("Length invalid: "+key);
        if(description.contains("yyyyMMdd")||Arrays.asList("req_date","org_req_date","send_time").contains(key)) {
            boolean time=limit!=null&&((Number)limit).intValue()==14||key.equals("send_time");
            if(!s.matches(time?"[0-9]{14}":"[0-9]{8}"))throw new IllegalArgumentException("Calendar format invalid");
            DateTimeFormatter fmt=DateTimeFormatter.ofPattern(time?"uuuuMMddHHmmss":"uuuuMMdd",Locale.ROOT).withResolverStyle(ResolverStyle.STRICT);
            try { if(time)LocalDateTime.parse(s,fmt); else LocalDate.parse(s,fmt); if(s.startsWith("0000"))throw new IllegalArgumentException("Year zero unsupported"); }
            catch(DateTimeException e) { throw new IllegalArgumentException("Calendar value invalid",e); }
        }
        String type=JsonUtil.string(f.get("raw_type"));
        if(description.contains("保留2位小数")||type.equals("大于0，保留2位小数")) {
            if(!s.matches("(?:0|[1-9][0-9]*)\\.[0-9]{2}")||(description+type).contains("大于0")&&s.equals("0.00"))throw new IllegalArgumentException("Invalid decimal amount");
        }
    }
}
