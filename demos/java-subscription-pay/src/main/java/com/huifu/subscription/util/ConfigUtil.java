package com.huifu.subscription.util;

import java.security.PrivateKey;
import java.security.PublicKey;
import java.util.Map;

/** 名称沿用原 Java RsaSecretKeyConstant；appId 对应报文 sys_id。 */
public final class ConfigUtil {
    public final String appId, productId, skillSource, projectNo, templateId, huifuId, host;
    public final PrivateKey PRI_KEY;
    public final PublicKey SYS_PUB_KEY;

    public ConfigUtil(String appId, PrivateKey PRI_KEY, PublicKey SYS_PUB_KEY) {
        this(appId, PRI_KEY, SYS_PUB_KEY, null, null);
    }
    public ConfigUtil(String appId, PrivateKey PRI_KEY, PublicKey SYS_PUB_KEY, String productId, String skillSource) {
        this(appId, PRI_KEY, SYS_PUB_KEY, productId, skillSource, "", "", "", "kac.cloudpnr.com");
    }
    public ConfigUtil(String appId, PrivateKey PRI_KEY, PublicKey SYS_PUB_KEY, String productId,
            String skillSource, String projectNo, String templateId, String huifuId, String host) {
        RequestHeaderUtil.validateSysId(appId);
        if (productId != null && (JsonUtil.utf8(productId).length < 1 || JsonUtil.utf8(productId).length > 32)) {
            throw new IllegalArgumentException("Invalid product ID");
        }
        if (PRI_KEY == null || SYS_PUB_KEY == null || !"RSA".equals(PRI_KEY.getAlgorithm()) || !"RSA".equals(SYS_PUB_KEY.getAlgorithm())) {
            throw new IllegalArgumentException("RSA keys required");
        }
        this.appId = appId; this.PRI_KEY = PRI_KEY; this.SYS_PUB_KEY = SYS_PUB_KEY;
        this.productId = productId; this.skillSource = source(skillSource);
        this.projectNo = projectNo; this.templateId = templateId; this.huifuId = huifuId; this.host = host;
    }
    public static String source(String explicit) {
        Map<String,Object> version = JsonUtil.object(JsonUtil.resource("api_data/version_data.json"));
        String value = explicit != null ? explicit : version.get("source_prefix") + "/" + version.get("version");
        RequestHeaderUtil.validateValue(value);
        return value;
    }
    private static String environment(String name, String fallback) {
        String value = System.getenv(name);
        return value == null || value.isEmpty() ? fallback : value;
    }
    /** 由显式 --live 调用；只读取原包的七个配置名。 */
    public static ConfigUtil fromEnv() {
        return new ConfigUtil(environment("appId", ""), RsaUtil.privateKey(environment("PRI_KEY", "")),
            RsaUtil.publicKey(environment("SYS_PUB_KEY", "")), null, null,
            environment("projectNo", ""), environment("templateId", ""), environment("huifuId", ""),
            environment("host", "kac.cloudpnr.com"));
    }
    public String baseUrl() {
        if (!host.matches("[a-zA-Z0-9.-]+(?::[0-9]+)?")) {
            throw new IllegalArgumentException("host must be a hostname, optionally with port");
        }
        return "https://" + host;
    }
}
