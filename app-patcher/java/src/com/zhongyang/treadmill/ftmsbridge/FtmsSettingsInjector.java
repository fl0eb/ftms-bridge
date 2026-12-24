package com.zhongyang.treadmill.ftmsbridge;

import android.app.Activity;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.ViewParent;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.util.WeakHashMap;

public class FtmsSettingsInjector {
    private static final WeakHashMap<Activity, FtmsSettingsView> VIEWS = new WeakHashMap<Activity, FtmsSettingsView>();
    private static final WeakHashMap<Activity, TextView> TABS = new WeakHashMap<Activity, TextView>();

    public static void attach(final Activity activity) {
        try {
            int wifiId = activity.getResources().getIdentifier("btn_wifi", "id", activity.getPackageName());
            int contentId = activity.getResources().getIdentifier("content", "id", activity.getPackageName());
            if (wifiId == 0 || contentId == 0) return;

            View wifiBtn = activity.findViewById(wifiId);
            final ViewGroup content = (ViewGroup) activity.findViewById(contentId);
            if (wifiBtn == null || content == null) return;

            ViewParent parent = wifiBtn.getParent();
            if (!(parent instanceof LinearLayout)) return;
            LinearLayout sidebar = (LinearLayout) parent;

            final FtmsSettingsView bridgeView = new FtmsSettingsView(activity);
            bridgeView.setVisibility(View.GONE);
            content.addView(bridgeView, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            VIEWS.put(activity, bridgeView);

            final TextView tab = new TextView(activity);
            tab.setText("FTMS Bridge");
            tab.setTextColor(Color.WHITE);
            tab.setTextSize(13);
            tab.setTypeface(null, Typeface.BOLD);
            tab.setGravity(Gravity.CENTER);
            tab.setPadding(8, 4, 8, 4);
            setTabSelected(tab, false);

            // Compact half-height tab so Clear Cache stays fully visible at the bottom
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, 38);
            lp.topMargin = 2;
            lp.bottomMargin = 2;
            sidebar.addView(tab, 0, lp);
            TABS.put(activity, tab);

            tab.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    bridgeView.setVisibility(View.VISIBLE);
                    bridgeView.bringToFront();
                    bridgeView.startPolling();
                    setTabSelected(tab, true);
                }
            });
        } catch (Exception ignored) {
        }
    }

    public static void hideIfShowing(Activity activity) {
        FtmsSettingsView v = VIEWS.get(activity);
        if (v != null && v.getVisibility() == View.VISIBLE) {
            v.stopPolling();
            v.setVisibility(View.GONE);
        }
        TextView tab = TABS.get(activity);
        if (tab != null) {
            setTabSelected(tab, false);
        }
    }

    private static void setTabSelected(TextView tab, boolean selected) {
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(Color.parseColor(selected ? "#F97316" : "#2D3748"));
        bg.setCornerRadius(6);
        tab.setBackground(bg);
    }
}
