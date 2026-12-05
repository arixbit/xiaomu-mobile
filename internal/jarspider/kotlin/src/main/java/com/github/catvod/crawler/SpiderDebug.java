package com.github.catvod.crawler;

import android.util.Log;

/**
 * Xiaomu's own SpiderDebug: the log sink spider jars call. Writes to the
 * Android log; messages are truncated so a chatty spider cannot flood it.
 */
public class SpiderDebug {

    private static final String TAG = "SpiderDebug";
    private static final int MAX_LENGTH = 4096;

    public static void log(Throwable th) {
        if (th != null) Log.w(TAG, th);
    }

    public static void log(String msg) {
        if (msg != null && !msg.isEmpty()) Log.d(TAG, trim(msg));
    }

    public static void log(String tag, String msg, Object... args) {
        if (msg != null && !msg.isEmpty()) {
            Log.d(tag, trim(args != null && args.length > 0 ? String.format(msg, args) : msg));
        }
    }

    private static String trim(String message) {
        return message.length() <= MAX_LENGTH ? message : message.substring(0, MAX_LENGTH);
    }
}
