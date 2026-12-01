package com.huifu.subscription.util;

import com.sun.net.httpserver.*;
import org.junit.jupiter.api.*;
import org.junit.jupiter.api.io.TempDir;
import static org.junit.jupiter.api.Assertions.*;
import java.io.*;
import java.net.*;
import java.nio.file.*;
import java.security.KeyStore;
import java.util.*;
import java.util.concurrent.*;
import javax.net.ssl.*;

class WireIT {
    @TempDir static Path temp;
    static FixtureUtil demo; static KeyStore trust; static HttpsServer https; static ExecutorService workers;
    static List<Map<String,Object>> seen=Collections.synchronizedList(new ArrayList<>());
    static String origin;
    @BeforeAll static void start() throws Exception {
        demo=new FixtureUtil(); Path keytool=Paths.get(System.getProperty("java.home"),"bin",isWindows()?"keytool.exe":"keytool");
        if(!Files.exists(keytool))keytool=Paths.get(System.getProperty("java.home")).getParent().resolve("bin").resolve(isWindows()?"keytool.exe":"keytool");
        Path keys=temp.resolve("local-test.jks");
        Process p=new ProcessBuilder(keytool.toString(),"-genkeypair","-alias","local","-keyalg","RSA","-keysize","2048","-storetype","JKS","-keystore",keys.toString(),"-storepass","test-only-password","-keypass","test-only-password","-dname","CN=localhost","-ext","SAN=dns:localhost","-validity","2","-noprompt")
                .redirectErrorStream(true).redirectOutput(temp.resolve("keytool.txt").toFile()).start();
        assertTrue(p.waitFor(60,TimeUnit.SECONDS)); assertEquals(0,p.exitValue(),"Temporary local TLS key generation failed");
        KeyStore ks=KeyStore.getInstance("JKS"); try(InputStream in=Files.newInputStream(keys)) { ks.load(in,"test-only-password".toCharArray()); }
        trust=KeyStore.getInstance("JKS"); trust.load(null,null); trust.setCertificateEntry("local",ks.getCertificate("local"));
        KeyManagerFactory km=KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()); km.init(ks,"test-only-password".toCharArray());
        SSLContext context=SSLContext.getInstance("TLS"); context.init(km.getKeyManagers(),null,null);
        https=HttpsServer.create(new InetSocketAddress("127.0.0.1",0),0); https.setHttpsConfigurator(new HttpsConfigurator(context));
        workers=Executors.newFixedThreadPool(4); https.setExecutor(workers);
        https.createContext("/",exchange->{
            try {
                String body=JsonUtil.utf8(JsonUtil.readLimited(exchange.getRequestBody(),1048576)),source=exchange.getRequestHeaders().getFirst(RequestHeaderUtil.SOURCE);
                seen.add(JsonUtil.map("path",exchange.getRequestURI().getPath(),"body",body,"source",new ArrayList<>(exchange.getRequestHeaders().get(RequestHeaderUtil.SOURCE)),"huifu",new ArrayList<>(exchange.getRequestHeaders().get(RequestHeaderUtil.HUIFU_ID))));
                if("disconnect".equals(source))return;
                if("redirect".equals(source)) { exchange.getResponseHeaders().set("Location",origin+"/redirected"); exchange.sendResponseHeaders(302,-1); return; }
                if("retry".equals(source)) { exchange.getResponseHeaders().set("Retry-After","0"); exchange.sendResponseHeaders(503,-1); return; }
                byte[] response;
                if("oversize".equals(source)) { response=new byte[1048577]; Arrays.fill(response,(byte)'a'); }
                else response=JsonUtil.utf8(demo.respond(exchange.getRequestURI().getPath(),body));
                exchange.sendResponseHeaders(200,response.length); try(OutputStream out=exchange.getResponseBody()) { out.write(response); }
            } finally { exchange.close(); }
        });
        https.start(); origin="https://localhost:"+https.getAddress().getPort();
    }
    static boolean isWindows() { return System.getProperty("os.name").toLowerCase(Locale.ROOT).contains("win"); }
    @AfterAll static void stop() { if(https!=null)https.stop(0); if(workers!=null)workers.shutdownNow(); }
    @BeforeEach void clear() { seen.clear(); }
    @Test void actualHttpsNineMethodsAndExactHeaders() throws Exception {
        try(HttpUtil transport=new HttpUtil(origin,trust)) {
            SubscriptionClientUtil client=new SubscriptionClientUtil(demo.config,transport);
            for(String slug:ContractUtil.outbound())assertEquals("00000000",FixtureUtil.invoke(client,slug,demo.request(slug)).get("resp_code"));
            for(String sys:Arrays.asList("0","00042-Ab_C"))new SubscriptionClientUtil(new ConfigUtil(sys,demo.merchant.getPrivate(),demo.platform.getPublic(),"different-product","override/2"),transport).querySubscription(FixtureUtil.sample("subscription-query","request"));
        }
        assertEquals(11,seen.size());
        for(int i=0;i<seen.size();i++) {
            Map<String,Object> item=seen.get(i),envelope=JsonUtil.object(JsonUtil.parse(JsonUtil.string(item.get("body"))));
            assertEquals(Collections.singletonList(i<9?"hfss/1.0.0":"override/2"),item.get("source"));
            assertEquals(Collections.singletonList(envelope.get("sys_id")),item.get("huifu"));
            if(i<9)assertEquals(ContractUtil.path(ContractUtil.outbound().get(i)),item.get("path"));
        }
    }
    @Test void certificateAndHostnameValidationRemainEnabled() throws Exception {
        try(HttpUtil untrusted=new HttpUtil(origin); HttpUtil wrongHost=new HttpUtil("https://127.0.0.1:"+https.getAddress().getPort(),trust)) {
            for(TransportUtil t:Arrays.asList(untrusted,wrongHost))assertThrows(IOException.class,()->new SubscriptionClientUtil(demo.config,t).querySubscription(FixtureUtil.sample("subscription-query","request")));
        }
        assertEquals(0,seen.size());
    }
    @Test void redirectsStatusRetriesAndDisconnectedRequestsAreNotRetried() throws Exception {
        try(HttpUtil t=new HttpUtil(origin,trust)) {
            for(String source:Arrays.asList("redirect","retry","disconnect")) {
                int before=seen.size(); SubscriptionClientUtil client=new SubscriptionClientUtil(new ConfigUtil("DEMO-SYSTEM",demo.merchant.getPrivate(),demo.platform.getPublic(),null,source),t);
                assertThrows(IOException.class,()->client.querySubscription(FixtureUtil.sample("subscription-query","request"))); assertEquals(before+1,seen.size(),source);
            }
        }
    }
    @Test void responseSizeAndOriginsEnforced() throws Exception {
        for(String url:Arrays.asList("http://localhost","https://u:p@localhost","https://localhost/path","https://localhost?x=1","https://localhost#x"))assertThrows(IllegalArgumentException.class,()->new HttpUtil(url));
        try(HttpUtil t=new HttpUtil(origin,trust)) {
            SubscriptionClientUtil c=new SubscriptionClientUtil(new ConfigUtil("DEMO-SYSTEM",demo.merchant.getPrivate(),demo.platform.getPublic(),null,"oversize"),t);
            assertThrows(IOException.class,()->c.querySubscription(FixtureUtil.sample("subscription-query","request")));
        }
    }
}
