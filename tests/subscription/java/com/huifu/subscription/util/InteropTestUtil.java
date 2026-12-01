package com.huifu.subscription.util;

import java.nio.file.*;
import java.security.*;
import java.util.*;
import javax.crypto.Cipher;

/** Test-only interop entrypoint: verifies another language and emits the same five vectors/signature/cipher. */
public final class InteropTestUtil {
    public static void main(String[] args) throws Exception {
        Path root=Paths.get(args[0]);
        PrivateKey privateKey=RsaUtil.privateKey(JsonUtil.utf8(Files.readAllBytes(root.resolve("private.pem"))));
        PublicKey publicKey=RsaUtil.publicKey(JsonUtil.utf8(Files.readAllBytes(root.resolve("public.pem"))));
        Map<String,Object> input=JsonUtil.object(JsonUtil.parse(JsonUtil.utf8(Files.readAllBytes(root.resolve(args[1])))));
        List<String> canonical=new ArrayList<>(); for(Object raw:JsonUtil.array(input.get("inputs")))canonical.add(JsonUtil.canonical(JsonUtil.parse(JsonUtil.string(raw))));
        if(!canonical.equals(input.get("canonical"))||!RsaUtil.verify(canonical.get(0),JsonUtil.string(input.get("signature")),publicKey))throw new IllegalArgumentException("Cross-language signature/JSON mismatch");
        Cipher c=Cipher.getInstance("RSA/ECB/PKCS1Padding"); c.init(Cipher.DECRYPT_MODE,privateKey);
        if(!"synthetic 中文".equals(JsonUtil.utf8(c.doFinal(RsaUtil.base64(JsonUtil.string(input.get("cipher")))))))throw new IllegalArgumentException("Cross-language cipher mismatch");
        Files.write(root.resolve(args[2]),JsonUtil.utf8(JsonUtil.canonical(JsonUtil.map("inputs",input.get("inputs"),"canonical",canonical,"signature",RsaUtil.sign(canonical.get(0),privateKey),"cipher",RsaUtil.encrypt("synthetic 中文",publicKey)))));
    }
}
