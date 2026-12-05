package com.github.arixbit.xiaomu_mobile.internal.jarspider

import dev.mygo.*

// Spike implementation of the jar bridge: proves the native-module round
// trip on device before the DexClassLoader host lands. Create records the
// request, Call answers canned TVBox JSON per method.

fun makeBridge(): Bridge = SpikeBridge()

private class SpikeBridge : Bridge {
    private var next = 0
    private val instances = mutableMapOf<String, Triple<String, String, String>>()

    override fun create(jarPath: String, apiClass: String, ext: String): String {
        val handle = "spike-${++next}"
        instances[handle] = Triple(jarPath, apiClass, ext)
        return handle
    }

    override fun call(handle: String, method: String, argsJSON: String): String {
        if (!instances.containsKey(handle)) throw IllegalStateException("unknown handle $handle")
        return when (method) {
            "home" -> """{"class":[{"type_id":"1","type_name":"桥测试"}],"list":[]}"""
            "category", "search", "detail" -> """{"list":[]}"""
            "player" -> """{"parse":0,"url":""}"""
            "live" -> ""
            else -> throw IllegalArgumentException("unknown method $method")
        }
    }

    override fun destroy(handle: String) {
        instances.remove(handle)
    }
}
