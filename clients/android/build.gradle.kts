// 根构建脚本：只声明插件，不在这里加依赖。
plugins {
    alias(libs.plugins.android.application) apply false
    alias(libs.plugins.kotlin.android) apply false
    alias(libs.plugins.kotlin.jvm) apply false
    alias(libs.plugins.kotlin.serialization) apply false
}

// 统一清理任务
tasks.register<Delete>("clean") {
    delete(rootProject.layout.buildDirectory)
}
