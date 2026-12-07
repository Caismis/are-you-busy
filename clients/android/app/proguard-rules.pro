# 目前 release 未开启混淆（isMinifyEnabled=false）。
# 开启混淆时注意：
# - kotlinx.serialization 生成的 serializer 需要保留，官方推荐加 serialization 的 consumer rules
# - OkHttp / Okio 不需要额外规则
# - 本项目的协议 DTO 都带 @Serializable，R8 全模式（full mode）下要保留其伴生 serializer
-keepattributes *Annotation*, InnerClasses
-dontnote kotlinx.serialization.AnnotationsKt

-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}

-keep,includedescriptorclasses class com.attentiongateway.core.model.**$$serializer { *; }
-keepclassmembers class com.attentiongateway.core.model.** {
    *** Companion;
}
-keepclasseswithmembers class com.attentiongateway.core.model.** {
    kotlinx.serialization.KSerializer serializer(...);
}

-keep,includedescriptorclasses class com.attentiongateway.core.outbox.**$$serializer { *; }
-keepclassmembers class com.attentiongateway.core.outbox.** {
    *** Companion;
}
-keepclasseswithmembers class com.attentiongateway.core.outbox.** {
    kotlinx.serialization.KSerializer serializer(...);
}
