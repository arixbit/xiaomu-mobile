// The Kotlin of the native module jarspider: an Android library, which mygo
// build adds to the app's Gradle build. The build sets its SDK levels, Java
// and Kotlin, and its dependency on MyGo's host library (dev.mygo), which
// brings coroutines: add only what the implementation uses.
plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.github.arixbit.xiaomu_mobile.internal.jarspider"
}

dependencies {
    // Spider jars link against OkHttp at runtime (the host provides it,
    // as in TVBox). OkHttp is Apache-2.0.
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
}
