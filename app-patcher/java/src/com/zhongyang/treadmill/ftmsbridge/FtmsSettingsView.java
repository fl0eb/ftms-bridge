package com.zhongyang.treadmill.ftmsbridge;

import android.content.Context;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Handler;
import android.os.Looper;
import android.text.InputFilter;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.CompoundButton;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;
import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import org.json.JSONObject;

public class FtmsSettingsView extends ScrollView {
    private static final String API_BASE = "http://127.0.0.1:9998";

    private final Handler ui = new Handler(Looper.getMainLooper());
    private TextView txtStatus;
    private TextView txtMetrics;
    private Switch swWifi;
    private Switch swBluetooth;
    private Switch swFtms;
    private Switch swWahoo;
    private Switch swSpeed;
    private Switch swHR;
    private EditText editName;
    private TextView txtAdvertised;
    private boolean updatingUI = false;
    private boolean polling = false;

    private final Runnable pollTask = new Runnable() {
        public void run() {
            if (!polling) return;
            fetchStatusAsync();
            ui.postDelayed(this, 2000);
        }
    };

    public FtmsSettingsView(Context ctx) {
        super(ctx);
        setBackgroundColor(Color.parseColor("#1A1D24"));
        setFillViewport(true);

        LinearLayout root = new LinearLayout(ctx);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(28, 22, 28, 28);
        addView(root, new LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView title = new TextView(ctx);
        title.setText("FTMS Bridge");
        title.setTextColor(Color.WHITE);
        title.setTextSize(22);
        title.setTypeface(null, Typeface.BOLD);
        root.addView(title);

        // Status Card
        LinearLayout card = makeCard(ctx);
        txtStatus = new TextView(ctx);
        txtStatus.setText("Checking daemon status...");
        txtStatus.setTextColor(Color.parseColor("#B8C4D4"));
        txtStatus.setTextSize(16);
        card.addView(txtStatus);

        txtMetrics = new TextView(ctx);
        txtMetrics.setText("");
        txtMetrics.setTextColor(Color.parseColor("#6EE7B7"));
        txtMetrics.setTextSize(15);
        txtMetrics.setPadding(0, 6, 0, 0);
        card.addView(txtMetrics);
        root.addView(card, marginParams(0, 14, 0, 14));

        swWifi = configSwitch(ctx, root, "Wi-Fi (DirCon)", "wifi");
        swBluetooth = configSwitch(ctx, root, "Bluetooth (USB stick)", "bluetooth");
        swFtms = configSwitch(ctx, root, "Incline control, standard FTMS", "ftms_control");
        swWahoo = configSwitch(ctx, root, "Emulate Wahoo KICKR RUN", "wahoo");
        TextView wahooHint = new TextView(ctx);
        wahooHint.setText("Puts \"KICKR RUN\" before your device name so apps offer incline control.");
        wahooHint.setTextColor(Color.parseColor("#A0AEC0"));
        root.addView(wahooHint, marginParams(0, 0, 0, 10));
        swSpeed = configSwitch(ctx, root, "Remote speed control: apps may move the belt faster", "speed_control");
        swHR = configSwitch(ctx, root, "Broadcast heart rate", "broadcast_hr");

        // Device name
        LinearLayout nameRow = makeCard(ctx);
        nameRow.setOrientation(LinearLayout.HORIZONTAL);
        nameRow.setGravity(Gravity.CENTER_VERTICAL);
        editName = new EditText(ctx);
        editName.setSingleLine(true);
        editName.setHint("Name shown in apps");
        editName.setTextColor(Color.WHITE);
        editName.setFilters(new InputFilter[]{new InputFilter.LengthFilter(29)});
        nameRow.addView(editName, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        Button btnName = makeButton(ctx, "Save name", "#2D3748");
        btnName.setOnClickListener(new OnClickListener() {
            public void onClick(View v) {
                editName.clearFocus();
                postConfigAsync("name", editName.getText().toString());
            }
        });
        nameRow.addView(btnName);
        root.addView(nameRow, marginParams(0, 0, 0, 4));
        txtAdvertised = new TextView(ctx);
        txtAdvertised.setTextColor(Color.parseColor("#A0AEC0"));
        root.addView(txtAdvertised, marginParams(0, 0, 0, 10));

        LinearLayout actions = new LinearLayout(ctx);
        actions.setOrientation(LinearLayout.HORIZONTAL);
        actions.setPadding(0, 16, 0, 0);

        Button btnRestart = makeButton(ctx, "Restart Service", "#D97706");
        btnRestart.setOnClickListener(new OnClickListener() {
            public void onClick(View v) {
                restartServiceAsync();
            }
        });
        LinearLayout.LayoutParams p2 = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        actions.addView(btnRestart, p2);

        root.addView(actions);
    }

    public void startPolling() {
        if (polling) return;
        polling = true;
        ui.removeCallbacks(pollTask);
        ui.post(pollTask);
    }

    public void stopPolling() {
        polling = false;
        ui.removeCallbacks(pollTask);
    }

    private LinearLayout makeCard(Context ctx) {
        LinearLayout card = new LinearLayout(ctx);
        card.setOrientation(LinearLayout.VERTICAL);
        card.setPadding(20, 16, 20, 16);
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(Color.parseColor("#252A34"));
        bg.setCornerRadius(10);
        card.setBackground(bg);
        return card;
    }

    private Switch configSwitch(Context ctx, LinearLayout parent, String label, final String key) {
        return addSwitchRow(ctx, parent, label, new CompoundButton.OnCheckedChangeListener() {
            public void onCheckedChanged(CompoundButton b, boolean checked) {
                if (!updatingUI) postConfigAsync(key, checked);
            }
        });
    }

    private Switch addSwitchRow(Context ctx, LinearLayout parent, String label, CompoundButton.OnCheckedChangeListener l) {
        LinearLayout row = makeCard(ctx);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);

        TextView tv = new TextView(ctx);
        tv.setText(label);
        tv.setTextColor(Color.WHITE);
        tv.setTextSize(17);
        row.addView(tv, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        Switch sw = new Switch(ctx);
        sw.setOnCheckedChangeListener(l);
        row.addView(sw);

        parent.addView(row, marginParams(0, 0, 0, 10));
        return sw;
    }

    private Button makeButton(Context ctx, String text, String hexColor) {
        Button b = new Button(ctx);
        b.setText(text);
        b.setTextColor(Color.WHITE);
        b.setTextSize(16);
        b.setAllCaps(false);
        GradientDrawable bg = new GradientDrawable();
        bg.setColor(Color.parseColor(hexColor));
        bg.setCornerRadius(8);
        b.setBackground(bg);
        b.setPadding(18, 16, 18, 16);
        return b;
    }

    private LinearLayout.LayoutParams marginParams(int l, int t, int r, int b) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.setMargins(l, t, r, b);
        return lp;
    }

    private void fetchStatusAsync() {
        new Thread(new Runnable() {
            public void run() {
                try {
                    String body = httpRequest("GET", API_BASE + "/status", null);
                    final JSONObject j = new JSONObject(body);
                    ui.post(new Runnable() {
                        public void run() {
                            applyStatus(j);
                        }
                    });
                } catch (Exception e) {
                    ui.post(new Runnable() {
                        public void run() {
                            txtStatus.setText("Service: STOPPED (tap Restart Service)");
                            txtStatus.setTextColor(Color.parseColor("#F87171"));
                            txtMetrics.setText("");
                        }
                    });
                }
            }
        }).start();
    }

    private void applyStatus(JSONObject j) {
        boolean mcu = j.optBoolean("mcu_connected", false);
        String ip = j.optString("ip", "");
        double speed = j.optDouble("speed_kmh", 0.0);
        int incline = j.optInt("incline", 0);
        int pulse = j.optInt("pulse", 0);

        String apps = j.optInt("wifi_clients", 0) > 0
                ? (j.optInt("bt_clients", 0) > 0 ? "Wi-Fi and Bluetooth" : "Wi-Fi")
                : (j.optInt("bt_clients", 0) > 0 ? "Bluetooth" : "none");

        txtStatus.setTextColor(Color.parseColor("#E2E8F0"));
        txtStatus.setText("Service: RUNNING   |   App: " + apps + "   |   MCU: " + (mcu ? "OK" : "Disconnected")
                + (ip.length() > 0 ? "\nWi-Fi IP: " + ip + ":36866" : ""));
        txtMetrics.setText(String.format("Live: %.1f km/h   |   Incline: %d%%   |   HR: %d bpm", speed, incline, pulse));

        updatingUI = true;
        swWifi.setChecked(j.optBoolean("wifi", true));
        swBluetooth.setChecked(j.optBoolean("bluetooth", true));
        swFtms.setChecked(j.optBoolean("ftms_control", true));
        swWahoo.setChecked(j.optBoolean("wahoo", false));
        swSpeed.setChecked(j.optBoolean("speed_control", false));
        swHR.setChecked(j.optBoolean("broadcast_hr", true));
        if (!editName.hasFocus()) editName.setText(j.optString("name", ""));
        txtAdvertised.setText("Apps see: " + j.optString("advertised_name", ""));
        updatingUI = false;
    }

    private void postConfigAsync(final String key, final Object val) {
        new Thread(new Runnable() {
            public void run() {
                try {
                    JSONObject obj = new JSONObject();
                    obj.put(key, val);
                    httpRequest("POST", API_BASE + "/config", obj.toString());
                    fetchStatusAsync();
                } catch (Exception e) {
                    ui.post(new Runnable() {
                        public void run() {
                            Toast.makeText(getContext(), "Service not running", Toast.LENGTH_SHORT).show();
                        }
                    });
                }
            }
        }).start();
    }

    private void restartServiceAsync() {
        Toast.makeText(getContext(), "Restarting FTMS Bridge...", Toast.LENGTH_SHORT).show();
        new Thread(new Runnable() {
            public void run() {
                try {
                    httpRequest("POST", API_BASE + "/restart", "{}");
                } catch (Exception e) {
                    // Fallback: launch watchdog via su if daemon is stopped
                    try {
                        Runtime.getRuntime().exec(new String[]{"su", "-c", "sh /data/local/ftms-bridge/start.sh"});
                    } catch (Exception ignored) {}
                }
                ui.postDelayed(new Runnable() {
                    public void run() {
                        fetchStatusAsync();
                    }
                }, 2000);
            }
        }).start();
    }

    private static String httpRequest(String method, String urlStr, String jsonBody) throws Exception {
        HttpURLConnection conn = (HttpURLConnection) new URL(urlStr).openConnection();
        conn.setRequestMethod(method);
        conn.setConnectTimeout(1500);
        conn.setReadTimeout(1500);
        if (jsonBody != null) {
            conn.setDoOutput(true);
            conn.setRequestProperty("Content-Type", "application/json");
            OutputStream os = conn.getOutputStream();
            os.write(jsonBody.getBytes("UTF-8"));
            os.close();
        }
        BufferedReader br = new BufferedReader(new InputStreamReader(conn.getInputStream(), "UTF-8"));
        StringBuilder sb = new StringBuilder();
        String line;
        while ((line = br.readLine()) != null) {
            sb.append(line);
        }
        br.close();
        conn.disconnect();
        return sb.toString();
    }
}
