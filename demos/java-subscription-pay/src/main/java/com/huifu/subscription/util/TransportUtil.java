package com.huifu.subscription.util;
import java.io.IOException;
import java.util.Map;
public interface TransportUtil extends AutoCloseable {
    String post(String path,String body,Map<String,String> headers) throws IOException;
    @Override default void close() throws IOException { }
}
