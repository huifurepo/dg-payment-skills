package com.huifu.subscription.util;

import java.util.*;
import java.util.function.BiFunction;

public final class MockTransportUtil implements TransportUtil {
    private final BiFunction<String,String,String> responder;
    public final List<Map<String,Object>> requests=new ArrayList<>();
    public MockTransportUtil(BiFunction<String,String,String> responder) { this.responder=responder; }
    @Override public String post(String path,String body,Map<String,String> headers) {
        requests.add(JsonUtil.map("path",path,"body",body,"headers",RequestHeaderUtil.validate(headers,body)));
        return responder.apply(path,body);
    }
}
