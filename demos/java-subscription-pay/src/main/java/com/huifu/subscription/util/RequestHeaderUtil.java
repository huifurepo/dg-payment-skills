package com.huifu.subscription.util;

import java.util.*;

public final class RequestHeaderUtil {
    public static final String SOURCE="jpt-x-skill-source", HUIFU_ID="jpt-x-skill-huifu_id", CONTENT_TYPE="application/json; charset=UTF-8";
    private RequestHeaderUtil() { }
    public static void validateValue(String value) {
        if(value==null||!value.matches("[\\x20-\\x7e]+")||!value.equals(value.trim()))throw new IllegalArgumentException("Invalid HTTP header value");
    }
    public static void validateSysId(String value) {
        validateValue(value); if(value.length()>32)throw new IllegalArgumentException("sys_id exceeds 32 ASCII bytes");
    }
    public static Map<String,String> create(ConfigUtil config,Map<String,Object> envelope) {
        Map<String,String> headers=new LinkedHashMap<>();
        headers.put("Content-Type",CONTENT_TYPE); headers.put(SOURCE,config.skillSource); headers.put(HUIFU_ID,JsonUtil.string(envelope.get("sys_id")));
        return headers;
    }
    public static Map<String,String> validate(Map<String,String> headers,String body) {
        Map<String,String> lowered=new HashMap<>();
        for(Map.Entry<String,String> h:headers.entrySet()) {
            if(h.getKey()==null||!h.getKey().matches("[A-Za-z0-9_-]+"))throw new IllegalArgumentException("Invalid HTTP header name");
            validateValue(h.getValue());
            if(lowered.put(h.getKey().toLowerCase(Locale.ROOT),h.getValue())!=null)throw new IllegalArgumentException("Duplicate HTTP header");
        }
        if(!CONTENT_TYPE.equals(lowered.get("content-type"))||!lowered.containsKey(SOURCE)||!lowered.containsKey(HUIFU_ID))throw new IllegalArgumentException("JSON and both tracking headers required");
        validateSysId(lowered.get(HUIFU_ID));
        if(!lowered.get(HUIFU_ID).equals(JsonUtil.object(JsonUtil.parse(body)).get("sys_id")))throw new IllegalArgumentException("Header must equal envelope sys_id");
        return new LinkedHashMap<>(headers);
    }
}
