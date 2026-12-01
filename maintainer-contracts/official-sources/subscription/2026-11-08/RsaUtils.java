package com.huifu.ssproxy.util.common.rsa;

//import org.slf4j.Logger;

//import org.slf4j.LoggerFactory;

import cn.hutool.core.util.StrUtil;
import com.alibaba.fastjson.JSON;
import com.alibaba.fastjson.JSONArray;
import com.alibaba.fastjson.JSONObject;
import com.alibaba.fastjson.serializer.SerializerFeature;

import javax.crypto.Cipher;
import java.nio.charset.StandardCharsets;
import java.security.*;
import java.security.interfaces.RSAPrivateKey;
import java.security.interfaces.RSAPublicKey;
import java.security.spec.PKCS8EncodedKeySpec;
import java.security.spec.X509EncodedKeySpec;
import java.util.*;


public class RsaUtils {

    //  private static final Logger logger = LoggerFactory.getLogger(RsaUtils.class);

    /**
     * RSA算法
     */
    private static final String RSA_ALGORITHM = "RSA";
    /**
     * RSA2签名算法
     */
    private static final String RSA_SIGNATURE_ALGORITHM = "SHA256WithRSA";
    /**
     * RSA公钥key
     */
    public static final String RSA_PUBLIC_KEY = "RSA_PUBLIC_KEY";
    /**
     * RSA私钥key
     */
    public static final String RSA_PRIVATE_KEY = "RSA_PRIVATE_KEY";
    public static final String EQUAL = "=";
    public static final String AMPERSAND = "&";

    /**
     * 生成RSA公私钥对：密钥格式PKCS8
     *
     * @param keysize 密钥长度：1024, 2048
     * @return RSA公、私钥对Map<String, String>
     * @throws Exception
     */
    public static Map<String, String> generateKeyPair(Integer keysize) {
        // 生成RSA Key
        KeyPairGenerator keyPairGenerator;
        try {
            keyPairGenerator = KeyPairGenerator.getInstance(RSA_ALGORITHM);
            keyPairGenerator.initialize(keysize);
            KeyPair keyPair = keyPairGenerator.generateKeyPair();
            RSAPublicKey publicKey = (RSAPublicKey) keyPair.getPublic();
            RSAPrivateKey privateKey = (RSAPrivateKey) keyPair.getPrivate();
            // Key --> Base64
            String publicKeyBase64 = Base64.getEncoder().encodeToString(publicKey.getEncoded());
            String privateKeyBase64 = Base64.getEncoder().encodeToString(privateKey.getEncoded());

            Map<String, String> ret = new HashMap<String, String>();
            ret.put(RSA_PUBLIC_KEY, publicKeyBase64);
            ret.put(RSA_PRIVATE_KEY, privateKeyBase64);
            return ret;
        } catch (Exception e) {
            // logger.error("Exception", e);
            return null;
        }
    }

    /**
     * RSA公钥验签
     *
     * @param data            待签名字符串
     * @param publicKeyBase64 公钥（Base64编码）
     * @return 验签结果
     * @throws Exception
     */
    public static boolean verify(String data, String publicKeyBase64, String sign) {
        // Base64 --> Key
        try {
            byte[] bytes = Base64.getDecoder().decode(publicKeyBase64);
            X509EncodedKeySpec keySpec = new X509EncodedKeySpec(bytes);
            KeyFactory keyFactory;
            keyFactory = KeyFactory.getInstance(RSA_ALGORITHM);
            PublicKey publicKey = keyFactory.generatePublic(keySpec);
            // verify
            Signature signature = Signature.getInstance(RSA_SIGNATURE_ALGORITHM);
            signature.initVerify(publicKey);
            signature.update(data.getBytes("UTF-8"));
            return signature.verify(Base64.getDecoder().decode(sign));
        } catch (Exception e) {
            // logger.warn("验签失败", e);
            return false;
        }

    }

    /**
     * RSA私钥签名：签名方式SHA1withRSA
     *
     * @param data             待签名字符串
     * @param privateKeyBase64 私钥（Base64编码）
     * @return 签名byte[]
     * @throws Exception
     */
    public static String sign(String data, String privateKeyBase64) {
        // Base64 --> Key
        try {
            byte[] bytes = Base64.getDecoder().decode(privateKeyBase64);
            PKCS8EncodedKeySpec keySpec = new PKCS8EncodedKeySpec(bytes);
            KeyFactory keyFactory;
            keyFactory = KeyFactory.getInstance(RSA_ALGORITHM);
            PrivateKey privateKey = keyFactory.generatePrivate(keySpec);
            // Sign
            Signature signature = Signature.getInstance(RSA_SIGNATURE_ALGORITHM);
            signature.initSign(privateKey);
            signature.update(data.getBytes("UTF-8"));
            return Base64.getEncoder().encodeToString(signature.sign());
        } catch (Exception e) {
            //  logger.warn("签名失败", e);
            return null;
        }
    }
    /**
     * 使用公钥加密
     *
     * @param content   明文
     * @param publicKey 公钥
     * @return 密文
     */
    public static String encrypt(String content, String publicKey) {
        if (StrUtil.isBlank(content)) {
            return content;
        }
        try {
            byte[] decoded = Base64.getDecoder().decode(publicKey);
            RSAPublicKey pubKey = (RSAPublicKey) KeyFactory.getInstance(RSA_ALGORITHM).generatePublic(new X509EncodedKeySpec(decoded));
            Cipher cipher = Cipher.getInstance(RSA_ALGORITHM);
            cipher.init(Cipher.ENCRYPT_MODE, pubKey);
            String outStr = Base64.getEncoder().encodeToString(cipher.doFinal(content.getBytes(StandardCharsets.UTF_8)));
            return outStr;
        } catch (Exception ex) {
            return content;
        }
    }

    /**
     * 使用私钥解密
     *
     * @param encryptContent 密文
     * @param privateKey     私钥
     * @return 明文
     */
    public static String decrypt(String encryptContent, String privateKey) {
        if (StrUtil.isBlank(encryptContent)) {
            return encryptContent;
        }
        try {
            byte[] inputByte = Base64.getDecoder().decode(encryptContent.getBytes(StandardCharsets.UTF_8));
            byte[] decoded = Base64.getDecoder().decode(privateKey);
            RSAPrivateKey priKey = (RSAPrivateKey) KeyFactory.getInstance(RSA_ALGORITHM).generatePrivate(new PKCS8EncodedKeySpec(decoded));
            Cipher cipher = Cipher.getInstance(RSA_ALGORITHM);
            cipher.init(Cipher.DECRYPT_MODE, priKey);
            String outStr = new String(cipher.doFinal(inputByte));
            return outStr;
        } catch (Exception ex) {
            return encryptContent;
        }
    }
    public static String sort4JsonString(String sourceJson) {
        if (StrUtil.isBlank(sourceJson)) {
            return sourceJson;
        }
        try {
            JSONObject jsonObject = JSON.parseObject(sourceJson);
            return JSON.toJSONString(jsonObject, SerializerFeature.SortField.MapSortField);
        } catch (Exception ex) {

            return null;
        }
    }

    public static String sort4JsonString(String sourceJson, int maxLayer) throws Exception {
        if (StrUtil.isBlank(sourceJson)) {
            return "";
        } else {
            Map m = (Map) JSONObject.parseObject(sourceJson, TreeMap.class);
            if (maxLayer > 0) {
                Iterator it = m.entrySet().iterator();

                while (it.hasNext()) {
                    Map.Entry entry = (Map.Entry) it.next();
                    int layer = 0;
                    if (entry.getValue() instanceof JSONArray) {
                        JSONArray array = (JSONArray) entry.getValue();
                        ++layer;
                        sortJsonArray(array, layer, maxLayer);
                    }
                }
            }

            return JSON.toJSONString(m);
        }
    }

    private static void sortJsonArray(JSONArray array, int layer, int maxLayer) throws Exception {
        if (layer >= maxLayer) {
            throw new Exception(String.format("json嵌套层数不超过 %d 层.", maxLayer));
        } else {
            for (int i = 0; i < array.size(); ++i) {
                JSONArray var10000;
                if (array.get(i) instanceof JSONArray) {
                    var10000 = (JSONArray) array.get(i);
                    ++layer;
                    sortJsonArray(var10000, layer, maxLayer);
                } else if (!(array.get(i) instanceof Comparable)) {
                    Map map = (Map) JSON.parseObject(array.get(i).toString(), TreeMap.class);
                    array.set(i, map);
                    Iterator it = map.entrySet().iterator();

                    while (it.hasNext()) {
                        Map.Entry entry = (Map.Entry) it.next();
                        if (entry.getValue() instanceof JSONArray) {
                            var10000 = (JSONArray) entry.getValue();
                            ++layer;
                            sortJsonArray(var10000, layer, maxLayer);
                        }
                    }
                }
            }

        }
    }
}
