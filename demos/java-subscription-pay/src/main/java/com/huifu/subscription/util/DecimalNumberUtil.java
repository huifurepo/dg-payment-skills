package com.huifu.subscription.util;

import java.math.BigDecimal;

/** Exact inbound decimal token; no binary floating point and no request coercion. */
public final class DecimalNumberUtil {
    private final BigDecimal value;
    public DecimalNumberUtil(String lexeme) {
        if(lexeme==null||lexeme.length()>128||!lexeme.matches("-?(?:0|[1-9][0-9]*)\\.[0-9]+"))
            throw new IllegalArgumentException("Unsupported response decimal (plain notation, maximum 128 bytes)");
        value=new BigDecimal(lexeme);
        if(lexeme.startsWith("-")&&value.signum()==0)throw new IllegalArgumentException("Negative zero unsupported");
    }
    public String canonical() { return value.toString(); }
}
