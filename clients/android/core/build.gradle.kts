// :core —— 纯 Kotlin/JVM 模块
//
// 刻意不依赖任何 Android API（不 import android.*），也不依赖协程：
// 这样 ./gradlew :core:test 在任意装了 JDK 17 的机器上就能跑，CI 里不需要 Android SDK。
// 所有与 Android 打交道的事情都放在 :app 里做，往这里传数据。
plugins {
    alias(libs.plugins.kotlin.jvm)
    alias(libs.plugins.kotlin.serialization)
}

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    // 只有序列化：设备的 JSON 契约（RawSignal / Outbox 持久化 / PendingNotification）都要用它。
    api(libs.kotlinx.serialization.json)

    testImplementation(libs.junit)
    testImplementation(kotlin("test"))
}

tasks.test {
    useJUnit()
    testLogging {
        events("passed", "skipped", "failed")
    }
}
