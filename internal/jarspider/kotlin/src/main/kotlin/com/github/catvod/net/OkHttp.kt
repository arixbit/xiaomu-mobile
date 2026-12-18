package com.github.catvod.net

import com.github.arixbit.xiaomu_mobile.internal.jarspider.Channel
import com.github.arixbit.xiaomu_mobile.internal.jarspider.forward
import com.github.catvod.crawler.Spider
import okhttp3.FormBody
import okhttp3.OkHttpClient
import okhttp3.Request

// Host-provided CatVod helpers. Clients obtained through client()/newBuilder()
// use the isolated session's broker. A jar's own sockets have no INTERNET grant.
object OkHttp {
    private lateinit var transport: OkHttpClient

    internal fun attach(channel: Channel) {
        transport = OkHttpClient.Builder().dns(Spider.safeDns())
            .addInterceptor { forward(channel, it.request()) }.build()
    }

    @JvmStatic fun client(): OkHttpClient = transport

    @JvmStatic @JvmOverloads
    fun string(url: String, headers: Map<String, String>? = null): String =
        execute(Request.Builder().url(url), headers)

    @JvmStatic @JvmOverloads
    fun post(url: String, params: Map<String, String>, headers: Map<String, String>? = null): String {
        val form = FormBody.Builder()
        params.forEach { (key, value) -> form.add(key, value) }
        return execute(Request.Builder().url(url).post(form.build()), headers)
    }

    private fun execute(builder: Request.Builder, headers: Map<String, String>?): String {
        headers?.forEach { (key, value) -> builder.header(key, value) }
        return client().newCall(builder.build()).execute().use { it.body!!.string() }
    }
}
