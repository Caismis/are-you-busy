// attention-gateway Android 客户端
//
// 模块划分：
//   :core  纯 Kotlin/JVM 模块，不依赖任何 Android API（应用分类、心跳策略、聚合、重传队列、通知映射）。
//          可以直接 ./gradlew :core:test 在普通 JVM 上跑单元测试，不需要 Android SDK。
//   :app   Android 应用（采集、前台服务、保活、通知、UI），依赖 :core。
pluginManagement {
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("com\\.google.*")
                includeGroupByRegex("androidx.*")
            }
        }
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}

rootProject.name = "attention-gateway-android"
include(":core")
include(":app")
