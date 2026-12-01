package com.huifu.subscription.util;

import java.io.*;
import java.net.URI;
import java.security.*;
import java.util.Map;
import javax.net.ssl.*;
import org.apache.hc.client5.http.classic.methods.HttpPost;
import org.apache.hc.client5.http.config.*;
import org.apache.hc.client5.http.impl.classic.*;
import org.apache.hc.client5.http.impl.io.PoolingHttpClientConnectionManagerBuilder;
import org.apache.hc.client5.http.ssl.SSLConnectionSocketFactoryBuilder;
import org.apache.hc.core5.http.*;
import org.apache.hc.core5.http.io.entity.StringEntity;
import org.apache.hc.core5.util.Timeout;

/** HTTPS-only, no automatic retries or redirects; custom trust means trusted certificates, never trust-all. */
public final class HttpUtil implements TransportUtil {
    private final String origin;
    private final CloseableHttpClient client;
    public HttpUtil(String baseUrl) { this(baseUrl,null); }
    @SuppressWarnings("deprecation")
    public HttpUtil(String baseUrl,KeyStore trustStore) {
        URI u=URI.create(baseUrl);
        if(!"https".equals(u.getScheme())||u.getHost()==null||u.getUserInfo()!=null||u.getQuery()!=null||u.getFragment()!=null||!(u.getPath().isEmpty()||u.getPath().equals("/"))||u.getPort()>65535)throw new IllegalArgumentException("Explicit HTTPS origin required");
        origin="https://"+u.getRawAuthority();
        try {
            TrustManagerFactory tm=TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()); tm.init(trustStore);
            SSLContext ssl=SSLContext.getInstance("TLS"); ssl.init(null,tm.getTrustManagers(),null);
            client=HttpClients.custom().disableAutomaticRetries().disableRedirectHandling().disableCookieManagement().disableContentCompression()
                .setConnectionManager(PoolingHttpClientConnectionManagerBuilder.create()
                    .setSSLSocketFactory(SSLConnectionSocketFactoryBuilder.create().setSslContext(ssl).setTlsVersions("TLSv1.2").build())
                    .setDefaultConnectionConfig(ConnectionConfig.custom().setConnectTimeout(Timeout.ofSeconds(5)).setSocketTimeout(Timeout.ofSeconds(20)).build()).build())
                .setDefaultRequestConfig(RequestConfig.custom().setConnectionRequestTimeout(Timeout.ofSeconds(5)).setResponseTimeout(Timeout.ofSeconds(20)).build()).build();
        } catch(GeneralSecurityException e) { throw new IllegalArgumentException("TLS trust configuration invalid",e); }
    }
    @Override public String post(String path,String body,Map<String,String> headers) throws IOException {
        if(!path.matches("/kac-institutepay-ser/api/[a-zA-Z0-9/]+"))throw new IllegalArgumentException("Invalid API path");
        Map<String,String> wire=RequestHeaderUtil.validate(headers,body);
        HttpPost request=new HttpPost(origin+path);
        for(Map.Entry<String,String> h:wire.entrySet())request.setHeader(h.getKey(),h.getValue());
        request.setEntity(new StringEntity(body,ContentType.create("application/json",java.nio.charset.StandardCharsets.UTF_8)));
        return client.execute(request,response->{
            if(response.getCode()!=200)throw new IOException("Non-200 response; query original request before retrying");
            if(response.getEntity()==null)throw new IOException("Empty response");
            try(InputStream in=response.getEntity().getContent()) { return JsonUtil.utf8(JsonUtil.readLimited(in,1048576)); }
        });
    }
    @Override public void close() throws IOException { client.close(); }
}
