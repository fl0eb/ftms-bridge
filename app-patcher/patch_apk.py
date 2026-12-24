#!/usr/bin/env python3
"""Open-source patcher for ZhongYang treadmill core.apk.

Applies:
  1. Dynamic user-app discovery in AppsActivity (keeps stock apps + floating HUD)
  2. ControlerService TCP JSON bridge on 127.0.0.1:9999 (FtmsBridge)
  3. Native Settings tab ("FTMS Bridge") with live status, toggles, and Restart Service button

No proprietary OEM APK or binary is stored in this repository; users supply their own core.apk.
"""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ADD_USER_APPS_SMALI = """
    invoke-direct {p0}, Lcom/zhongyang/treadmill/activity/AppsActivity;->addUserApps()V

    return-void
.end method

.method private addUserApps()V
    .locals 10

    new-instance v0, Ljava/util/HashSet;

    invoke-direct {v0}, Ljava/util/HashSet;-><init>()V

    iget-object v1, p0, Lcom/zhongyang/treadmill/activity/AppsActivity;->mAppList:Ljava/util/List;

    invoke-interface {v1}, Ljava/util/List;->iterator()Ljava/util/Iterator;

    move-result-object v1

    :goto_0
    invoke-interface {v1}, Ljava/util/Iterator;->hasNext()Z

    move-result v2

    if-eqz v2, :cond_0

    invoke-interface {v1}, Ljava/util/Iterator;->next()Ljava/lang/Object;

    move-result-object v2

    check-cast v2, Ljava/util/Map;

    const-string v3, "packageName"

    invoke-interface {v2, v3}, Ljava/util/Map;->get(Ljava/lang/Object;)Ljava/lang/Object;

    move-result-object v2

    check-cast v2, Ljava/lang/String;

    if-eqz v2, :goto_0

    invoke-virtual {v0, v2}, Ljava/util/HashSet;->add(Ljava/lang/Object;)Z

    goto :goto_0

    :cond_0
    invoke-virtual {p0}, Lcom/zhongyang/treadmill/activity/AppsActivity;->getPackageManager()Landroid/content/pm/PackageManager;

    move-result-object v1

    new-instance v2, Landroid/content/Intent;

    const-string v3, "android.intent.action.MAIN"

    invoke-direct {v2, v3}, Landroid/content/Intent;-><init>(Ljava/lang/String;)V

    const-string v3, "android.intent.category.LAUNCHER"

    invoke-virtual {v2, v3}, Landroid/content/Intent;->addCategory(Ljava/lang/String;)Landroid/content/Intent;

    const/4 v3, 0x0

    invoke-virtual {v1, v2, v3}, Landroid/content/pm/PackageManager;->queryIntentActivities(Landroid/content/Intent;I)Ljava/util/List;

    move-result-object v2

    invoke-interface {v2}, Ljava/util/List;->iterator()Ljava/util/Iterator;

    move-result-object v2

    :cond_1
    :goto_1
    invoke-interface {v2}, Ljava/util/Iterator;->hasNext()Z

    move-result v3

    if-eqz v3, :cond_2

    invoke-interface {v2}, Ljava/util/Iterator;->next()Ljava/lang/Object;

    move-result-object v3

    check-cast v3, Landroid/content/pm/ResolveInfo;

    iget-object v4, v3, Landroid/content/pm/ResolveInfo;->activityInfo:Landroid/content/pm/ActivityInfo;

    if-eqz v4, :cond_1

    iget-object v5, v4, Landroid/content/pm/ActivityInfo;->applicationInfo:Landroid/content/pm/ApplicationInfo;

    if-eqz v5, :cond_1

    iget-boolean v6, v5, Landroid/content/pm/ApplicationInfo;->enabled:Z

    if-eqz v6, :cond_1

    iget v6, v5, Landroid/content/pm/ApplicationInfo;->flags:I

    and-int/lit8 v6, v6, 0x1

    if-nez v6, :cond_1

    iget-object v6, v4, Landroid/content/pm/ActivityInfo;->packageName:Ljava/lang/String;

    if-eqz v6, :cond_1

    invoke-virtual {v0, v6}, Ljava/util/HashSet;->contains(Ljava/lang/Object;)Z

    move-result v7

    if-nez v7, :cond_1

    const-string v7, "com.zhongyang."

    invoke-virtual {v6, v7}, Ljava/lang/String;->startsWith(Ljava/lang/String;)Z

    move-result v7

    if-nez v7, :cond_1

    const-string v7, "com.android.adialog"

    invoke-virtual {v6, v7}, Ljava/lang/String;->equals(Ljava/lang/Object;)Z

    move-result v7

    if-nez v7, :cond_1

    invoke-virtual {v0, v6}, Ljava/util/HashSet;->add(Ljava/lang/Object;)Z

    new-instance v7, Ljava/util/HashMap;

    invoke-direct {v7}, Ljava/util/HashMap;-><init>()V

    const-string v8, "appName"

    invoke-virtual {v3, v1}, Landroid/content/pm/ResolveInfo;->loadLabel(Landroid/content/pm/PackageManager;)Ljava/lang/CharSequence;

    move-result-object v9

    invoke-interface {v9}, Ljava/lang/CharSequence;->toString()Ljava/lang/String;

    move-result-object v9

    invoke-interface {v7, v8, v9}, Ljava/util/Map;->put(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;

    const-string v8, "packageName"

    invoke-interface {v7, v8, v6}, Ljava/util/Map;->put(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;

    const-string v8, "appIcon"

    invoke-virtual {v3, v1}, Landroid/content/pm/ResolveInfo;->loadIcon(Landroid/content/pm/PackageManager;)Landroid/graphics/drawable/Drawable;

    move-result-object v9

    invoke-interface {v7, v8, v9}, Ljava/util/Map;->put(Ljava/lang/Object;Ljava/lang/Object;)Ljava/lang/Object;

    iget-object v8, p0, Lcom/zhongyang/treadmill/activity/AppsActivity;->mAppList:Ljava/util/List;

    invoke-interface {v8, v7}, Ljava/util/List;->add(Ljava/lang/Object;)Z

    goto :goto_1

    :cond_2
    return-void
.end method"""


def run(cmd):
    print("+", " ".join(str(c) for c in cmd))
    subprocess.run(cmd, check=True)


def replace_once(path: Path, target: str, replacement: str):
    text = path.read_text(encoding="utf-8")
    if target not in text:
        raise RuntimeError(f"Hook anchor not found in {path}")
    path.write_text(text.replace(target, replacement, 1), encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description="Patch ZhongYang core.apk for FTMS Bridge + dynamic Apps grid")
    parser.add_argument("--input", required=True, help="Path to original stock core.apk")
    parser.add_argument("--output", required=True, help="Path to output signed APK")
    parser.add_argument("--keystore", required=True, help="Path to JKS signing keystore")
    parser.add_argument("--ks-pass", required=True, help="Keystore password")
    parser.add_argument("--alias", default="treadmill", help="Key alias")
    parser.add_argument("--android-jar", default="/usr/lib/android-sdk/platforms/android-23/android.jar")
    args = parser.parse_args()

    patcher_dir = Path(__file__).resolve().parent
    with tempfile.TemporaryDirectory(prefix="zy_patch_") as tmp:
        tmp_path = Path(tmp)
        classes_dir = tmp_path / "classes"
        bridge_smali_dir = tmp_path / "bridge_smali"
        apk_dir = tmp_path / "apk"
        classes_dir.mkdir()

        # 1. Compile Java hooks -> DEX -> smali
        java_files = list((patcher_dir / "java" / "stubs").rglob("*.java")) + \
                     list((patcher_dir / "java" / "src").rglob("*.java"))
        run(["javac", "--release", "8", "-cp", args.android_jar, "-d", str(classes_dir)] + [str(f) for f in java_files])
        shutil.rmtree(classes_dir / "androidx", ignore_errors=True)
        shutil.rmtree(classes_dir / "com" / "zhongyang" / "treadmill" / "controler", ignore_errors=True)
        dex_file = tmp_path / "bridge.dex"
        run(["dalvik-exchange", "--dex", f"--output={dex_file}", str(classes_dir)])
        run(["java", "-jar", "/usr/share/java/baksmali.jar", "d", str(dex_file), "-o", str(bridge_smali_dir)])

        # 2. Disassemble stock core.apk (raw resources untouched)
        run(["apktool", "d", "-r", "-f", args.input, "-o", str(apk_dir)])

        # 3. Copy compiled bridge smali classes into apk smali tree
        smali_root = apk_dir / "smali"
        shutil.copytree(bridge_smali_dir / "com" / "zhongyang" / "treadmill" / "ftmsbridge",
                        smali_root / "com" / "zhongyang" / "treadmill" / "ftmsbridge", dirs_exist_ok=True)

        # 4. Patch AppsActivity.smali (dynamic user-app discovery)
        apps_smali = smali_root / "com" / "zhongyang" / "treadmill" / "activity" / "AppsActivity.smali"
        replace_once(apps_smali, "    :cond_5\n    return-void\n.end method", "    :cond_5\n" + ADD_USER_APPS_SMALI)

        # 5. Patch ControlerService.smali (start FtmsBridge in onCreate)
        ctrl_smali = smali_root / "com" / "zhongyang" / "treadmill" / "controler" / "ControlerService.smali"
        replace_once(
            ctrl_smali,
            "    invoke-super {p0}, Landroid/app/IntentService;->onCreate()V",
            "    invoke-super {p0}, Landroid/app/IntentService;->onCreate()V\n\n"
            "    invoke-static {p0}, Lcom/zhongyang/treadmill/ftmsbridge/FtmsBridge;->start(Landroid/content/Context;)V",
        )

        # 6. Patch SettingsActivity.smali (inject FTMS Bridge tab in onCreate + hide on other tab clicks)
        settings_smali = smali_root / "com" / "zhongyang" / "treadmill" / "activity" / "SettingsActivity.smali"
        replace_once(
            settings_smali,
            "    invoke-direct {p0}, Lcom/zhongyang/treadmill/activity/SettingsActivity;->initFragment()V",
            "    invoke-direct {p0}, Lcom/zhongyang/treadmill/activity/SettingsActivity;->initFragment()V\n\n"
            "    invoke-static {p0}, Lcom/zhongyang/treadmill/ftmsbridge/FtmsSettingsInjector;->attach(Landroid/app/Activity;)V",
        )
        replace_once(
            settings_smali,
            "    invoke-virtual {p1}, Landroid/view/View;->getId()I",
            "    invoke-static {p0}, Lcom/zhongyang/treadmill/ftmsbridge/FtmsSettingsInjector;->hideIfShowing(Landroid/app/Activity;)V\n\n"
            "    invoke-virtual {p1}, Landroid/view/View;->getId()I",
        )

        # 7. Rebuild, zipalign, and sign (v1 JAR signing for Android 5.1 compatibility)
        unsigned_apk = tmp_path / "unsigned.apk"
        aligned_apk = tmp_path / "aligned.apk"
        run(["apktool", "b", str(apk_dir), "-o", str(unsigned_apk)])
        run(["zipalign", "-f", "4", str(unsigned_apk), str(aligned_apk)])
        run([
            "apksigner", "sign",
            "--v1-signing-enabled", "true",
            "--v2-signing-enabled", "false",
            "--ks", args.keystore,
            "--ks-pass", f"pass:{args.ks_pass}",
            "--key-pass", f"pass:{args.ks_pass}",
            "--ks-key-alias", args.alias,
            "--out", args.output,
            str(aligned_apk),
        ])
        run(["apksigner", "verify", "--verbose", args.output])
        print(f"SUCCESS: Patched APK written to {args.output}")


if __name__ == "__main__":
    main()
