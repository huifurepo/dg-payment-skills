package com.huifu.subscription.util;

import java.security.*;
import java.security.interfaces.RSAKey;
import java.security.spec.*;
import java.util.Base64;
import javax.crypto.Cipher;

public final class RsaUtil {
    private RsaUtil() { }
    private static byte[] der(String text,String label) {
        String value=text.trim();
        if(value.startsWith("-----BEGIN ")) {
            String begin="-----BEGIN "+label+"-----",end="-----END "+label+"-----";
            if(!value.startsWith(begin)||!value.endsWith(end))throw new IllegalArgumentException("PKCS8/SPKI PEM required");
            value=value.substring(begin.length(),value.length()-end.length()).replaceAll("[\\r\\n\\t ]", "");
        }
        return base64(value);
    }
    public static byte[] base64(String text) {
        if(text==null || text.length()%4!=0 || !text.matches("(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?"))throw new IllegalArgumentException("Invalid Base64");
        return Base64.getDecoder().decode(text);
    }
    public static PrivateKey privateKey(String value) {
        try { return KeyFactory.getInstance("RSA").generatePrivate(new PKCS8EncodedKeySpec(der(value,"PRIVATE KEY"))); }
        catch(GeneralSecurityException e) { throw new IllegalArgumentException("Invalid RSA private key",e); }
    }
    public static PublicKey publicKey(String value) {
        try { return KeyFactory.getInstance("RSA").generatePublic(new X509EncodedKeySpec(der(value,"PUBLIC KEY"))); }
        catch(GeneralSecurityException e) { throw new IllegalArgumentException("Invalid RSA public key",e); }
    }
    public static String sign(String raw,PrivateKey key) {
        try { Signature s=Signature.getInstance("SHA256withRSA"); s.initSign(key); s.update(JsonUtil.utf8(raw)); return Base64.getEncoder().encodeToString(s.sign()); }
        catch(GeneralSecurityException e) { throw new IllegalArgumentException("RSA signing failed",e); }
    }
    public static boolean verify(String raw,String signature,PublicKey key) {
        try { Signature s=Signature.getInstance("SHA256withRSA"); s.initVerify(key); s.update(JsonUtil.utf8(raw)); return s.verify(base64(signature)); }
        catch(GeneralSecurityException | IllegalArgumentException e) { return false; }
    }
    public static String encrypt(String plain,PublicKey key) {
        byte[] bytes=JsonUtil.utf8(plain);
        if(plain.isEmpty()||plain.codePointCount(0,plain.length())>64||bytes.length>size(key)-11)throw new IllegalArgumentException("Sensitive plaintext too long/empty");
        try { Cipher c=Cipher.getInstance("RSA/ECB/PKCS1Padding"); c.init(Cipher.ENCRYPT_MODE,key); return Base64.getEncoder().encodeToString(c.doFinal(bytes)); }
        catch(GeneralSecurityException e) { throw new IllegalArgumentException("RSA encryption failed",e); }
    }
    public static void validateCiphertext(String value,PublicKey key) {
        if(base64(value).length!=size(key))throw new IllegalArgumentException("Invalid RSA ciphertext length");
    }
    private static int size(Key key) {
        if(!(key instanceof RSAKey))throw new IllegalArgumentException("RSA key required");
        return (((RSAKey)key).getModulus().bitLength()+7)/8;
    }
    public static KeyPair generate() {
        try { KeyPairGenerator g=KeyPairGenerator.getInstance("RSA"); g.initialize(2048); return g.generateKeyPair(); }
        catch(GeneralSecurityException e) { throw new IllegalStateException(e); }
    }
    public static String sha256(String raw) {
        try { StringBuilder s=new StringBuilder(); for(byte b:MessageDigest.getInstance("SHA-256").digest(JsonUtil.utf8(raw)))s.append(String.format(java.util.Locale.ROOT,"%02x",b&255)); return s.toString(); }
        catch(GeneralSecurityException e) { throw new IllegalStateException(e); }
    }
}
