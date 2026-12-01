/**
 * 汇付天下有限公司
 * Copyright (c) 2006-2023 ChinaPnR,Inc.All Rights Reserved.
 */
package com.huifu.ssproxy.util.common;

import cn.hutool.extra.spring.SpringUtil;
import org.apache.http.HttpEntity;
import org.apache.http.NameValuePair;
import org.apache.http.ParseException;
import org.apache.http.client.config.RequestConfig;
import org.apache.http.client.entity.UrlEncodedFormEntity;
import org.apache.http.client.methods.CloseableHttpResponse;
import org.apache.http.client.methods.HttpGet;
import org.apache.http.client.methods.HttpPost;
import org.apache.http.client.methods.HttpRequestBase;
import org.apache.http.entity.ContentType;
import org.apache.http.entity.StringEntity;
import org.apache.http.entity.mime.HttpMultipartMode;
import org.apache.http.entity.mime.MultipartEntityBuilder;
import org.apache.http.entity.mime.content.FileBody;
import org.apache.http.impl.client.CloseableHttpClient;
import org.apache.http.impl.client.HttpClientBuilder;
import org.apache.http.impl.client.HttpClients;
import org.apache.http.impl.conn.PoolingHttpClientConnectionManager;
import org.apache.http.message.BasicNameValuePair;
import org.apache.http.util.EntityUtils;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.UnsupportedEncodingException;
import java.nio.charset.Charset;
import java.util.*;
import java.util.concurrent.ScheduledThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.locks.ReentrantLock;

/**
 * @author kefeng.zheng
 * @version v 0.1
 */

public class HttpClientUtils {
    /**
     * 是否使用连接池
     */
    private static boolean userConnectionManager = false;
    /**
     * 连接池最大连接数
     */
    private static int maxTotal = 500;
    /**
     * 默认每个Route的最大连接数
     */
    private static int maxPerRoute = 100;
    /**
     * 是否回收过期连接
     */
    private static boolean evictExpiredConnections = false;
    /**
     * 空闲连接最长空闲时间（秒为单位）
     * 超过此事件将被回收
     */
    private static long evictIdleConnectionsMaxIdleTime = 120L;
    /**
     * 指从连接池获取连接的timeout超出预设时间(
     * 从连接池获取连接的超时时间，如果连接池里连接都被用了，且超过设定时间,就会报错connectionrequesttimeout，
     * 会抛出超时异常
     */
    private static int connectionRequestTimeout = 30000;
    /**
     * 指客户端从服务器读取数据的timeout超出预期设定时间，超出后会抛出SocketTimeOutException
     */
    private static int socketTimeout = 20000;
    /**
     * 指客户端和服务器建立连接的timeout.
     * 就是http请求的三个阶段，一：建立连接；二：数据传送；三，断开连接。
     * 如果与服务器(这里指数据库)请求建立连接的时间超过ConnectionTimeOut，就会抛 ConnectionTimeOutException，
     * 即服务器连接超时，没有在规定的时间内建立连接。
     */
    private static int connectTimout = 20000;

    private static CloseableHttpClient httpClient;
    private static final ReentrantLock lock = new ReentrantLock();


    public static String httpPost(String url, String json) throws Exception {
        return httpPost(url, null, null, json, true, null, (String) null);
    }

    public static String httpPost(String url, Map<String, String> headers, String json) throws Exception {
        return httpPost(url, null, null, json, true, null, (String) null);
    }

    public static CloseableHttpClient getHttpClient() {
        if (httpClient == null) {
            lock.lock();

            try {
                if (httpClient == null) {

                    HttpClientBuilder httpClientBuilder = HttpClients.custom();
                    RequestConfig requestConfig = RequestConfig.custom().
                            setSocketTimeout(socketTimeout).
                            setConnectTimeout(connectTimout).
                            setConnectionRequestTimeout(connectionRequestTimeout).build();
                    httpClientBuilder.setDefaultRequestConfig(requestConfig);
                    if (userConnectionManager) {
                        httpClientBuilder.setConnectionManager(cm);
                        if (evictExpiredConnections) {
                            httpClientBuilder.evictExpiredConnections();
                        }
                        if (evictIdleConnectionsMaxIdleTime > 0L) {
                            httpClientBuilder.evictIdleConnections(evictIdleConnectionsMaxIdleTime, TimeUnit.SECONDS);
                        }
                    }
                    httpClient = httpClientBuilder.build();
                }
            } finally {
                lock.unlock();
            }
        }

        return httpClient;
    }

    public static String httpPost(String url, Map<String, String> headers, Map<String, Object> params, String json, boolean isJson, FileBody fileBody, String fileParam)
            throws Exception {
        HttpPost httpPost = new HttpPost(url);
        if (null != headers) {
            for (Iterator localIterator = headers.entrySet().iterator(); localIterator.hasNext(); ) {
                Map.Entry entry = (Map.Entry) localIterator.next();
                httpPost.addHeader((String) entry.getKey(), (String) entry.getValue());
            }
        }
        if (fileBody != null) {
            MultipartEntityBuilder builder = MultipartEntityBuilder.create();
            builder.setCharset(Charset.forName("UTF-8"));
            builder.setMode(HttpMultipartMode.BROWSER_COMPATIBLE);

            builder.addPart(fileParam, fileBody);
            for (Map.Entry<String, Object> entry : params.entrySet()) {
                if (entry.getValue() != null) {
                    builder.addTextBody(entry.getKey(), entry.getValue().toString(), ContentType.APPLICATION_FORM_URLENCODED.withCharset("utf-8"));
                }
            }
            httpPost.setEntity(builder.build());
        }
        if ((fileBody == null) && (null != params)) {
            try {
                httpPost.setEntity(new UrlEncodedFormEntity(covertParams2NVPS(params), "UTF-8"));
            } catch (UnsupportedEncodingException e) {
                throw e;
            }
        }
        if ((isJson) && (json != null) && (json.length() != 0)) {
            StringEntity entity = new StringEntity(json, "UTF-8");
            entity.setContentEncoding("UTF-8");
            entity.setContentType("application/json");
            httpPost.setEntity(entity);
        }
        return getResult(httpPost);
    }

    private static String getResult(HttpRequestBase httpRequest) throws Exception {
        StringBuilder sb = new StringBuilder();
        CloseableHttpResponse response = null;
        BufferedReader br = null;
        CloseableHttpClient httpClient = null;
        try {
            // httpClient = HttpClients.createDefault();
            if (userConnectionManager) {
                httpClient = getHttpClient();
            } else {
                RequestConfig requestConfig = RequestConfig.custom().
                        setSocketTimeout(socketTimeout).
                        setConnectTimeout(connectTimout).
                        setConnectionRequestTimeout(connectionRequestTimeout).build();
                HttpClientBuilder httpClientBuilder = HttpClients.custom();
                httpClientBuilder.setDefaultRequestConfig(requestConfig);
                httpClient = httpClientBuilder.build();
            }

            response = httpClient.execute(httpRequest);
            int respCode = response.getStatusLine().getStatusCode();

            if (200 == respCode) {
                HttpEntity entity = response.getEntity();
                br = new BufferedReader(new InputStreamReader(entity.getContent(), "UTF-8"));
                String len;
                while ((len = br.readLine()) != null) {
                    sb.append(len);
                }
            } else {
                sb.append(response.getEntity() == null ? "" : EntityUtils.toString(response.getEntity(), "UTF-8"));
            }
            return sb.toString();
        } catch (UnsupportedOperationException | ParseException | IOException e) {
            throw e;
        } finally {
            if (null != br) {
                try {
                    br.close();
                } catch (IOException e) {
                }
            }
            if (null != response) {
                try {
                    response.close();
                } catch (IOException e) {
                }
            }
            if (null != httpClient) {
                if (!userConnectionManager) {
                    try {
                        httpClient.close();
                    } catch (IOException ioe) {
                    }
                }
            }
        }
    }

    private static List<NameValuePair> covertParams2NVPS(Map<String, Object> params) {
        List<NameValuePair> paramList = new LinkedList();
        for (Map.Entry<String, Object> entry : params.entrySet()) {
            paramList.add(new BasicNameValuePair(entry.getKey(), null == entry.getValue() ? "" : entry.getValue().toString()));
        }
        return paramList;
    }

    private static PoolingHttpClientConnectionManager cm = null;

    /**
     * 初始化
     */
    static {
        if (userConnectionManager) {
            cm = new PoolingHttpClientConnectionManager();
            cm.setMaxTotal(maxTotal);
            cm.setDefaultMaxPerRoute(maxPerRoute);
        }
    }

    private static void closeExpiredConnectionsPeriodTask(int timeUnitBySecond, final PoolingHttpClientConnectionManager cm) {
        ScheduledThreadPoolExecutor executorService = new ScheduledThreadPoolExecutor(1);
        executorService.scheduleAtFixedRate(() -> {
            if (cm != null) {
                // 关闭过期的链接
                cm.closeExpiredConnections();
                // 选择关闭 空闲30秒的链接
                cm.closeIdleConnections(30, TimeUnit.SECONDS);
            }
        }, 10L, (long) timeUnitBySecond, TimeUnit.MINUTES);
    }


    public static String httpGet(String url, HashMap<String, String> headers) throws Exception {
        HttpGet httpGet = new HttpGet(url);
        if (null != headers) {
            for (Iterator localIterator = headers.entrySet().iterator(); localIterator.hasNext(); ) {
                Map.Entry entry = (Map.Entry) localIterator.next();
                httpGet.addHeader((String) entry.getKey(), (String) entry.getValue());
            }
        }
        return getResult(httpGet);
    }


}
