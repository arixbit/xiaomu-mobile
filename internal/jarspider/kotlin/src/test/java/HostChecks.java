package com.github.arixbit.xiaomu_mobile.internal.jarspider;

import com.github.catvod.crawler.Spider;
import com.google.gson.JsonParser;
import okhttp3.HttpUrl;

import java.io.*;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Modifier;
import java.net.InetAddress;
import java.util.Arrays;
import java.util.Base64;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

// Standalone JVM checks with the release AAR classes, SDK stubs and module dependencies.
// No Android runtime, fixture dex, live server or external network needed.
public final class HostChecks {
    interface Operation { void run() throws Exception; }

    static void rejects(Class<?> expected, Operation op) throws Exception {
        try {
            op.run();
        } catch (Exception e) {
            if (expected.isInstance(e)) return;
            throw e;
        }
        throw new AssertionError("Expected rejection: " + expected);
    }

    static void check(boolean ok) {
        if (!ok) throw new AssertionError();
    }

    public static void failingInit() {
        throw new UnsatisfiedLinkError("fixture");
    }

    static void bridgeErrors() throws Exception {
        try {
            HostChecks.class.getMethod("failingInit").invoke(null);
            throw new AssertionError("expected reflected failure");
        } catch (InvocationTargetException e) {
            check(SpiderServiceKt.spiderErrorCode(e) == 7);
        }
        var nativeError = new UnsatisfiedLinkError("fixture");
        check(SpiderServiceKt.spiderErrorCode(nativeError) == 7);
        check(SpiderServiceKt.spiderErrorCode(new InvocationTargetException(
                new ExceptionInInitializerError(nativeError))) == 7);
        check(SpiderServiceKt.spiderErrorCode(new InvocationTargetException(new ClassNotFoundException())) == 1);
        check(SpiderServiceKt.spiderErrorCode(new InvocationTargetException(new NoSuchMethodError())) == 1);
        check(SpiderServiceKt.spiderErrorCode(new InvocationTargetException(new NoClassDefFoundError())) == 1);
        check(SpiderServiceKt.spiderErrorCode(new IOException()) == 5);
        check(SpiderServiceKt.spiderErrorCode(new InvocationTargetException(
                new RuntimeException("UnsatisfiedLinkError", nativeError))) == 6);
        check(SpiderServiceKt.spiderErrorCode(new InvocationTargetException(null) {
            public Throwable getCause() { throw new AssertionError("custom accessor"); }
            public String getMessage() { throw new AssertionError("private message"); }
        }) == 6);
        Throwable deep = nativeError;
        for (int i = 0; i < 10; i++) deep = new InvocationTargetException(deep);
        check(SpiderServiceKt.spiderErrorCode(deep) == 6);
    }

    static void hostNetworkAbi() throws Exception {
        var dns = Spider.class.getMethod("safeDns");
        var client = Spider.class.getMethod("client");
        check(Modifier.isStatic(dns.getModifiers()) && dns.getReturnType() == okhttp3.Dns.class);
        check(Modifier.isStatic(client.getModifiers()) && client.getReturnType() == okhttp3.OkHttpClient.class);
        var resolver = (okhttp3.Dns) dns.invoke(null);
        check(resolver != okhttp3.Dns.SYSTEM);
        for (var host : new String[]{"127.0.0.1", "::1", "10.0.0.1", "example.com"}) {
            rejects(java.net.UnknownHostException.class, () -> resolver.lookup(host));
        }
    }

    static void dispatch() throws Exception {
        var old = new Spider() {
            public String homeVideoContent() { return "raw"; }
            public String searchContent(String key, boolean quick) { return key + quick; }
            public Object[] proxy(Map<String, String> params) {
                check("part".equals(params.get("do")));
                check("bytes=0-1".equals(params.get("Range")));
                return new Object[]{206, "video/mp4", new ByteArrayInputStream(new byte[]{-1, 0}),
                        Map.of("Content-Range", "bytes 0-1/3")};
            }
        };
        check(DispatchKt.dispatch(old, "homeVideo", "{}").equals("raw"));
        check(DispatchKt.dispatch(old, "search", "{\"key\":\"x\",\"quick\":true}").equals("xtrue"));
        check(DispatchKt.dispatch(old, "search", "{\"pg\":\"2\"}").equals("{\"list\":[]}"));
        var modern = new Spider() {
            public String searchContent(String key, boolean quick, String page) { return page; }
        };
        check(DispatchKt.dispatch(modern, "search", "{\"pg\":\"7\"}").equals("7"));
        var proxy = JsonParser.parseString(DispatchKt.dispatch(old, "proxy",
                "{\"params\":{\"do\":\"part\"},\"headers\":{\"Range\":\"bytes=0-1\"}}")).getAsJsonObject();
        check(proxy.get("status").getAsInt() == 206 && proxy.get("mime").getAsString().equals("video/mp4"));
        check(proxy.get("body").getAsString().equals("/wA="));
        check(proxy.getAsJsonObject("headers").get("Content-Range").getAsString().equals("bytes 0-1/3"));

        var bytes = new byte[WireKt.BODY_LIMIT];
        Arrays.fill(bytes, (byte) 255);
        var large = DispatchKt.proxyResponse(new Object[]{200, "", new ByteArrayInputStream(bytes)});
        check(large.length() <= WireKt.RESULT_LIMIT);
        check(Base64.getDecoder().decode(JsonParser.parseString(large).getAsJsonObject()
                .get("body").getAsString()).length == bytes.length);
        var oversized = new ByteArrayInputStream(new byte[bytes.length + 1]) {
            boolean closed;
            public void close() { closed = true; }
        };
        rejects(TooLarge.class, () -> DispatchKt.proxyResponse(new Object[]{200, "", oversized}));
        check(oversized.closed);
        rejects(BadProxy.class, () -> DispatchKt.proxyResponse(
                new Object[]{200, "bad\r\n", new ByteArrayInputStream(bytes)}));
    }

    static void network() throws Exception {
        for (var ip : new String[]{"0.0.0.0", "127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1",
                "100.64.1.1", "169.254.169.254", "198.18.0.1", "224.0.0.1", "::1", "fe80::1",
                "fc00::1", "::ffff:127.0.0.1", "64:ff9b::a00:1", "2002:7f00:1::1"}) {
            check(!NetworkKt.isPublic(InetAddress.getByName(ip)));
        }
        NetworkKt.checkTarget(HttpUrl.get("https://example.com/"));
        for (var host : new String[]{"localhost", "device.local", "127.0.0.1", "[::1]", "user@example.com"}) {
            rejects(IllegalArgumentException.class, () -> NetworkKt.checkTarget(HttpUrl.get("https://" + host)));
        }
        var origin = HttpUrl.get("https://example.com/");
        rejects(IllegalArgumentException.class, () -> NetworkKt.checkTarget(HttpUrl.get("http://example.com/")));
        rejects(IllegalArgumentException.class, () -> NetworkKt.checkTarget(origin.resolve("http://example.com/next")));
        rejects(IllegalArgumentException.class, () -> NetworkKt.checkTarget(origin.resolve("//127.0.0.1/next")));
    }

    static void consecutiveRequests() throws Exception {
        var replies = new ByteArrayOutputStream();
        var out = new DataOutputStream(replies);
        out.writeInt(200);
        WireKt.text(out, "https://example.com/first", WireKt.HEADER_LIMIT);
        WireKt.text(out, "Content-Disposition:attachment; filename=影片.mp4\n", WireKt.HEADER_LIMIT);
        WireKt.frame(out, new byte[]{1, 2, 3, 4}, WireKt.BODY_LIMIT);
        out.writeInt(206);
        WireKt.text(out, "https://example.com/second", WireKt.HEADER_LIMIT);
        WireKt.text(out, "Content-Type:video/mp4\n", WireKt.HEADER_LIMIT);
        WireKt.frame(out, new byte[]{5, 6}, WireKt.BODY_LIMIT);
        out.writeInt(0);
        out.writeInt(-1);

        var input = new DataInputStream(new ByteArrayInputStream(replies.toByteArray()));
        var output = new DataOutputStream(OutputStream.nullOutputStream());
        var closed = new AtomicBoolean();
        Closeable channel = () -> closed.set(true);
        var first = new okhttp3.Request.Builder().url("https://example.com/first").build();
        var second = first.newBuilder().url("https://example.com/second").build();
        rejects(IllegalArgumentException.class, () -> NetworkKt.exchange(input, output, channel, first));
        check(!closed.get());
        try (var response = NetworkKt.exchange(input, output, channel, second)) {
            check(response.code() == 206 && response.request().url().equals(second.url()));
            check("video/mp4".equals(response.header("Content-Type")));
            check(Arrays.equals(response.body().bytes(), new byte[]{5, 6}));
        }
        rejects(IOException.class, () -> NetworkKt.exchange(input, output, channel, first));
        rejects(TooLarge.class, () -> NetworkKt.exchange(input, output, channel, first));
        check(input.available() == 0 && !closed.get());

        var incomplete = new ByteArrayOutputStream();
        var partial = new DataOutputStream(incomplete);
        partial.writeInt(200);
        WireKt.text(partial, first.url().toString(), WireKt.HEADER_LIMIT);
        WireKt.text(partial, "", WireKt.HEADER_LIMIT);
        partial.writeInt(2);
        partial.writeByte(1);
        var broken = new DataInputStream(new ByteArrayInputStream(incomplete.toByteArray()));
        rejects(EOFException.class, () -> NetworkKt.exchange(broken, output, channel, first));
        check(closed.get());
    }

    static void invalidUpstreamStatus() throws Exception {
        var headers = new okhttp3.Headers.Builder().add("Content-Type", "video/mp4").build();
        var request = new okhttp3.Request.Builder().url("https://example.com/next").build();
        for (int code : new int[]{0, -1, 199, 600}) {
            var replies = new ByteArrayOutputStream();
            var out = new DataOutputStream(replies);
            NetworkKt.writeReply(out, "https://example.com/invalid", new Reply(code, headers, new byte[]{9}));
            NetworkKt.writeReply(out, request.url().toString(), new Reply(200, headers, new byte[]{1, 2}));
            var in = new DataInputStream(new ByteArrayInputStream(replies.toByteArray()));
            var sink = new DataOutputStream(OutputStream.nullOutputStream());
            var closed = new AtomicBoolean();
            Closeable channel = () -> closed.set(true);
            try {
                NetworkKt.exchange(in, sink, channel, request);
                throw new AssertionError("accepted invalid status");
            } catch (Exception e) {
                check("spider network request rejected".equals(e.getMessage()));
            }
            try (var response = NetworkKt.exchange(in, sink, channel, request)) {
                check(response.code() == 200 && Arrays.equals(response.body().bytes(), new byte[]{1, 2}));
            }
            check(in.available() == 0 && !closed.get());
        }
    }

    static void bindingError(String expected, Operation op) throws Exception {
        try {
            op.run();
            throw new AssertionError("expected binding error");
        } catch (IllegalStateException e) {
            if (!expected.equals(e.getMessage())) throw new AssertionError(e.getMessage());
        }
    }

    static void binding() throws Exception {
        var ready = new CountDownLatch(0);
        var open = new AtomicBoolean(false);
        JarspiderKt.awaitConnection(ready, open, () -> true);
        bindingError("蜘蛛初始化失败", () -> JarspiderKt.awaitConnection(ready, open, () -> false));
        bindingError("蜘蛛初始化失败", () -> JarspiderKt.awaitConnection(ready, open,
                () -> { throw new SecurityException(); }));
        bindingError("蜘蛛隔离服务已断开", () ->
                JarspiderKt.awaitConnection(ready, new AtomicBoolean(true), () -> true));
        var expired = new CountDownLatch(1) {
            public boolean await(long timeout, TimeUnit unit) { return false; }
        };
        bindingError("蜘蛛调用超时", () -> JarspiderKt.awaitConnection(expired, open, () -> true));
    }

    static byte[] archive(String... names) throws Exception {
        var bytes = new ByteArrayOutputStream();
        try (var zip = new ZipOutputStream(bytes)) {
            for (var name : names) {
                zip.putNextEntry(new ZipEntry(name));
                zip.write(name.length());
                zip.closeEntry();
            }
        }
        return bytes.toByteArray();
    }

    public static void main(String[] args) throws Exception {
        bridgeErrors();
        hostNetworkAbi();
        dispatch();
        network();
        consecutiveRequests();
        invalidUpstreamStatus();
        binding();
        rejects(TooLarge.class, () -> WireKt.frame(new DataInputStream(
                new ByteArrayInputStream(new byte[]{127, -1, -1, -1})), 64));
        rejects(IllegalArgumentException.class, () -> SpiderServiceKt.extractDex(archive("classes2.dex")));
        check(SpiderServiceKt.cacheKey(new byte[]{1, 2, 3}).equals(
                "11dea2daa4bb07beb43faf2d6c330f458a0c8524ace29de3e574c965eb61902e"));
        var buffers = SpiderServiceKt.extractDex(archive("classes2.dex", "classes.dex"));
        check(buffers.length == 2 && buffers[0].isDirect() && buffers[0].isReadOnly());
        check(buffers[0].get() == 11 && buffers[1].get() == 12);
        System.out.println("HostChecks OK: bridge errors, host ABI, dispatch, proxy, HTTPS policy, consecutive requests, invalid status, binding, IPC bounds, dex buffers");
    }
}
