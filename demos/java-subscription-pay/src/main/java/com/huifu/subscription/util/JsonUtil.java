package com.huifu.subscription.util;

import com.fasterxml.jackson.core.*;
import java.io.*;
import java.nio.ByteBuffer;
import java.nio.charset.*;
import java.util.*;

/** Strict JSON and Fastjson-compatible signing bytes; never use a default serializer for signatures. */
public final class JsonUtil {
    private JsonUtil() { }
    public static Map<String,Object> object(Object value) {
        if (!(value instanceof Map)) throw new IllegalArgumentException("JSON object required");
        @SuppressWarnings("unchecked") Map<String,Object> result = (Map<String,Object>) value;
        return result;
    }
    public static List<?> array(Object value) {
        if (!(value instanceof List)) throw new IllegalArgumentException("JSON array required");
        return (List<?>) value;
    }
    public static String string(Object value) {
        if (!(value instanceof String)) throw new IllegalArgumentException("String required");
        unicode((String) value);
        return (String) value;
    }
    public static Map<String,Object> map(Object... values) {
        Map<String,Object> m = new LinkedHashMap<>();
        if (values.length % 2 != 0) throw new IllegalArgumentException("Pairs required");
        for (int i=0;i<values.length;i+=2) m.put(string(values[i]), values[i+1]);
        return m;
    }
    public static byte[] utf8(String value) { unicode(value); return value.getBytes(StandardCharsets.UTF_8); }
    public static String utf8(byte[] value) {
        try { return StandardCharsets.UTF_8.newDecoder().onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT).decode(ByteBuffer.wrap(value)).toString(); }
        catch (CharacterCodingException e) { throw new IllegalArgumentException("Invalid UTF-8", e); }
    }
    static void unicode(String value) {
        for (int i=0;i<value.length();i++) {
            char c=value.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (++i>=value.length() || !Character.isLowSurrogate(value.charAt(i))) throw new IllegalArgumentException("Invalid Unicode");
            } else if (Character.isLowSurrogate(c)) throw new IllegalArgumentException("Invalid Unicode");
        }
    }
    public static Object parse(String raw) {
        return parse(raw,false);
    }
    /** Synchronous responses may contain exact decimal tokens. */
    public static Object parseResponse(String raw) { return parse(raw,true); }
    private static Object parse(String raw,boolean response) {
        unicode(raw);
        try (JsonParser parser = new JsonFactory().createParser(raw)) {
            Object value = read(parser, parser.nextToken(), 0,response);
            if (parser.nextToken()!=null) throw new IllegalArgumentException("Trailing JSON");
            canonical(value);
            return value;
        } catch (IOException e) { throw new IllegalArgumentException("Invalid JSON", e); }
    }
    private static Object read(JsonParser p, JsonToken t, int depth,boolean response) throws IOException {
        if (depth>64 || t==null) throw new IllegalArgumentException("JSON depth/token invalid");
        switch (t) {
            case START_OBJECT:
                Map<String,Object> m=new LinkedHashMap<>();
                while (p.nextToken()!=JsonToken.END_OBJECT) {
                    if (p.currentToken()!=JsonToken.FIELD_NAME) throw new IllegalArgumentException("Object key required");
                    String key=p.currentName(); unicode(key);
                    if (m.containsKey(key)) throw new IllegalArgumentException("Duplicate JSON key");
                    m.put(key,read(p,p.nextToken(),depth+1,response));
                }
                return m;
            case START_ARRAY:
                List<Object> list=new ArrayList<>();
                while (p.nextToken()!=JsonToken.END_ARRAY) list.add(read(p,p.currentToken(),depth+1,response));
                return list;
            case VALUE_STRING: return string(p.getText());
            case VALUE_NUMBER_INT:
                String n=p.getText();
                if (n.equals("-0")) throw new IllegalArgumentException("Negative zero unsupported");
                return Long.valueOf(n);
            case VALUE_NUMBER_FLOAT:
                if(response)return new DecimalNumberUtil(p.getText());
                throw new IllegalArgumentException("Only exact signed 64-bit integer JSON supported outside responses");
            case VALUE_TRUE: return true;
            case VALUE_FALSE: return false;
            case VALUE_NULL: return null;
            default: throw new IllegalArgumentException("Only exact signed 64-bit integer JSON supported");
        }
    }
    public static String canonical(Object value) { StringBuilder s=new StringBuilder(); append(s,value,0); return s.toString(); }
    private static void append(StringBuilder s,Object v,int depth) {
        if (depth>64) throw new IllegalArgumentException("JSON nesting limit");
        if (v instanceof Map) {
            TreeMap<String,Object> sorted=new TreeMap<>();
            for (Map.Entry<?,?> e:((Map<?,?>)v).entrySet()) { String k=string(e.getKey()); if(e.getValue()!=null) sorted.put(k,e.getValue()); }
            s.append('{'); boolean comma=false;
            for(Map.Entry<String,Object> e:sorted.entrySet()) { if(comma)s.append(','); append(s,e.getKey(),depth+1); s.append(':'); append(s,e.getValue(),depth+1); comma=true; }
            s.append('}');
        } else if (v instanceof List) {
            s.append('['); boolean comma=false;
            for(Object x:(List<?>)v) { if(comma)s.append(','); append(s,x,depth+1); comma=true; }
            s.append(']');
        } else if(v instanceof String) {
            String t=string(v); s.append('"');
            for(int i=0;i<t.length();i++) {
                char c=t.charAt(i);
                switch(c) {
                    case '"': s.append("\\\""); break; case '\\': s.append("\\\\"); break;
                    case '\b': s.append("\\b"); break; case '\f': s.append("\\f"); break;
                    case '\n': s.append("\\n"); break; case '\r': s.append("\\r"); break; case '\t': s.append("\\t"); break;
                    default:
                        if(c<32 || c>=127&&c<=159 || c==0x2028 || c==0x2029) {
                            s.append("\\u"); String hex=Integer.toHexString(c).toUpperCase(Locale.ROOT);
                            for(int j=hex.length();j<4;j++)s.append('0'); s.append(hex);
                        } else s.append(c);
                }
            }
            s.append('"');
        } else if(v instanceof DecimalNumberUtil) s.append(((DecimalNumberUtil)v).canonical());
        else if(v==null) s.append("null");
        else if(v instanceof Boolean || v instanceof Long || v instanceof Integer || v instanceof Short || v instanceof Byte) s.append(v);
        else throw new IllegalArgumentException("Unsupported JSON type/number");
    }
    public static byte[] readLimited(InputStream in,int limit) throws IOException {
        ByteArrayOutputStream out=new ByteArrayOutputStream(); byte[] b=new byte[8192]; int n;
        while((n=in.read(b))!=-1) { if(out.size()+n>limit)throw new IOException("Body too large"); out.write(b,0,n); }
        return out.toByteArray();
    }
    public static Object resource(String name) {
        try(InputStream in=JsonUtil.class.getResourceAsStream("/"+name)) {
            if(in==null)throw new IOException("Missing resource"); return parse(utf8(readLimited(in,2*1024*1024)));
        } catch(IOException e) { throw new IllegalStateException("Resource load failed",e); }
    }
}
