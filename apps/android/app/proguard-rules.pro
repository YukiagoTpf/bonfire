# Release builds are shrunk with R8. Keep the error messages readable in
# crash reports.
-keepattributes SourceFile,LineNumberTable
-renamesourcefileattribute SourceFile

# Glance brings WorkManager 2.7, whose Room 2.2 makes the database by name
# with newInstance(). Room's own rule keeps the class but, in R8's full mode,
# not its constructor: the app then dies at start.
-keep class * extends androidx.room.RoomDatabase { <init>(); }

# WebView's system provider calls the AndroidX boundary interfaces by name.
-keep interface org.chromium.support_lib_boundary.** { *; }
