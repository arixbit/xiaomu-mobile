package com.github.catvod.crawler;

import android.content.Context;

import java.io.ByteArrayInputStream;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * Xiaomu's own compatibility base class for TVBox/CatVod jar spiders.
 *
 * Spider jars are compiled against a host-provided class with this exact
 * name and method set; the signatures below are the public Spider API
 * surface those jars link against. The implementation is written for
 * Xiaomu (no third-party code): defaults return empty TVBox JSON so a
 * spider that overrides nothing still behaves.
 */
public abstract class Spider {

    public String siteKey;

    public void init(Context context) throws Exception {
    }

    public void init(Context context, String extend) throws Exception {
        init(context);
    }

    public String homeContent(boolean filter) throws Exception {
        return "{\"class\":[]}";
    }

    public String homeVideoContent() throws Exception {
        return "{\"list\":[]}";
    }

    public String categoryContent(String tid, String pg, boolean filter, HashMap<String, String> extend) throws Exception {
        return "{\"list\":[]}";
    }

    public String detailContent(List<String> ids) throws Exception {
        return "{\"list\":[]}";
    }

    public String searchContent(String key, boolean quick) throws Exception {
        return searchContent(key, quick, "1");
    }

    public String searchContent(String key, boolean quick, String pg) throws Exception {
        return "{\"list\":[]}";
    }

    public String playerContent(String flag, String id, List<String> vipFlags) throws Exception {
        return "{}";
    }

    public String liveContent(String url) throws Exception {
        return "";
    }

    public boolean manualVideoCheck() throws Exception {
        return false;
    }

    public boolean isVideoFormat(String url) throws Exception {
        return false;
    }

    public Object[] proxy(Map<String, String> params) throws Exception {
        return new Object[]{404, "text/plain", new ByteArrayInputStream(new byte[0])};
    }

    public String action(String action) throws Exception {
        return "{}";
    }

    public void destroy() {
    }
}
