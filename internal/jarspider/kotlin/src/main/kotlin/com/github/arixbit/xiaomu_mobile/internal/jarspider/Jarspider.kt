package com.github.arixbit.xiaomu_mobile.internal.jarspider

import com.github.catvod.crawler.Spider
import dalvik.system.DexClassLoader
import dev.mygo.Native
import org.json.JSONObject
import java.io.File

// The Android jar-spider bridge: loads a spider jar (dex) with
// DexClassLoader against Xiaomu's own CatVod compatibility classes
// (com.github.catvod.crawler.Spider/SpiderDebug, written for Xiaomu) and
// dispatches the classic Spider methods. Calls run on the calling Go
// goroutine's thread, so spider network I/O stays off the UI thread.

fun makeBridge(): Bridge = AndroidBridge()

private class AndroidBridge : Bridge {
    private var next = 0
    private val spiders = mutableMapOf<String, Spider>()

    override fun create(jarPath: String, apiClass: String, ext: String): String {
        val context = Native.context
        val jar = File(jarPath)
        if (!jar.isFile) throw IllegalArgumentException("spider jar not found: $jarPath")
        val optimized = File(context.codeCacheDir, "jarspider").apply { mkdirs() }
        val loader = DexClassLoader(jar.absolutePath, optimized.absolutePath, null, context.classLoader)
        val cls = loader.loadClass("com.github.catvod.spider.$apiClass")
        val spider = cls.getDeclaredConstructor().newInstance() as Spider
        spider.init(context, ext)
        val handle = "jar-${++next}"
        spiders[handle] = spider
        return handle
    }

    override fun call(handle: String, method: String, argsJSON: String): String {
        val spider = spiders[handle] ?: throw IllegalStateException("unknown handle $handle")
        val args = if (argsJSON.isBlank()) JSONObject() else JSONObject(argsJSON)
        return when (method) {
            "home" -> spider.homeContent(args.optBoolean("filter", true))
            "category" -> spider.categoryContent(
                args.optString("tid"), args.optString("pg", "1"),
                args.optBoolean("filter", false), stringMap(args.optJSONObject("extend"))
            )
            "detail" -> spider.detailContent(stringList(args.optJSONArray("ids")))
            "search" -> spider.searchContent(
                args.optString("key"), args.optBoolean("quick", false), args.optString("pg", "1")
            )
            "player" -> spider.playerContent(
                args.optString("flag"), args.optString("id"), stringList(args.optJSONArray("vipFlags"))
            )
            "live" -> spider.liveContent(args.optString("url"))
            else -> throw IllegalArgumentException("unknown method $method")
        }
    }

    override fun destroy(handle: String) {
        spiders.remove(handle)?.destroy()
    }

    private fun stringList(array: org.json.JSONArray?): List<String> {
        if (array == null) return emptyList()
        return List(array.length()) { array.optString(it) }
    }

    private fun stringMap(obj: JSONObject?): HashMap<String, String> {
        val map = HashMap<String, String>()
        if (obj != null) {
            val keys = obj.keys()
            while (keys.hasNext()) {
                val key = keys.next()
                map[key] = obj.optString(key)
            }
        }
        return map
    }
}
