package com.zhongyang.treadmill.ftmsbridge;

import android.content.Context;
import android.content.Intent;
import android.util.Log;
import androidx.localbroadcastmanager.content.LocalBroadcastManager;
import com.zhongyang.treadmill.controler.ControlerService;
import com.zhongyang.treadmill.controler.Treadmill;
import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.io.OutputStreamWriter;
import java.io.PrintWriter;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import org.json.JSONObject;

public class FtmsBridge {
    private static final String TAG = "FtmsBridge";
    private static volatile boolean started = false;

    public static synchronized void start(final Context ctx) {
        if (started) {
            return;
        }
        started = true;
        final Context appCtx = ctx.getApplicationContext();
        Thread t = new Thread(new Runnable() {
            public void run() {
                runServer(appCtx);
            }
        }, "FtmsBridgeServer");
        t.setDaemon(true);
        t.start();
    }

    private static void runServer(Context ctx) {
        while (true) {
            ServerSocket server = null;
            try {
                server = new ServerSocket(9999, 4, InetAddress.getByName("127.0.0.1"));
                Log.i(TAG, "Listening on 127.0.0.1:9999");
                while (true) {
                    final Socket sock = server.accept();
                    handleClient(ctx, sock);
                }
            } catch (Exception e) {
                Log.e(TAG, "Server error: " + e.getMessage());
                try {
                    if (server != null) server.close();
                } catch (Exception ignored) {}
                try {
                    Thread.sleep(3000);
                } catch (InterruptedException ignored) {}
            }
        }
    }

    private static void handleClient(final Context ctx, final Socket sock) {
        final boolean[] alive = new boolean[]{true};
        Thread reader = new Thread(new Runnable() {
            public void run() {
                try {
                    BufferedReader br = new BufferedReader(new InputStreamReader(sock.getInputStream(), "UTF-8"));
                    String line;
                    while ((line = br.readLine()) != null) {
                        handleCommand(ctx, line);
                    }
                } catch (Exception ignored) {
                } finally {
                    alive[0] = false;
                }
            }
        }, "FtmsBridgeReader");
        reader.setDaemon(true);
        reader.start();

        try {
            PrintWriter pw = new PrintWriter(new OutputStreamWriter(sock.getOutputStream(), "UTF-8"), true);
            while (alive[0] && !sock.isClosed()) {
                JSONObject obj = new JSONObject();
                obj.put("running", Treadmill.isTreadmillRunning());
                obj.put("speed", Treadmill.getSpeed());
                obj.put("incline", Treadmill.getIncline());
                obj.put("pulse", Treadmill.getPulse());
                obj.put("steps", Treadmill.getSteps());
                pw.println(obj.toString());
                if (pw.checkError()) {
                    break;
                }
                Thread.sleep(1000);
            }
        } catch (Exception ignored) {
        } finally {
            alive[0] = false;
            try {
                sock.close();
            } catch (Exception ignored) {}
        }
    }

    private static void handleCommand(Context ctx, String line) {
        try {
            JSONObject cmd = new JSONObject(line);
            if (!Treadmill.isTreadmillRunning()) {
                return;
            }
            boolean updated = false;
            if (cmd.has("set_incline")) {
                int target = cmd.getInt("set_incline");
                if (target < 0) target = 0;
                if (target > 15) target = 15;
                Treadmill.setIncline(target);
                updated = true;
                Log.i(TAG, "Applied remote incline: " + target);
            }
            if (cmd.has("set_speed")) {
                int targetSpeed = cmd.getInt("set_speed");
                if (targetSpeed < 8) targetSpeed = 8;
                if (targetSpeed > 180) targetSpeed = 180;
                Treadmill.setTargetSpeed(targetSpeed);
                updated = true;
                Log.i(TAG, "Applied remote speed (0.1 km/h): " + targetSpeed);
            }
            if (updated) {
                Intent intent = new Intent(ControlerService.ACTION_UPDATE_SPORTDATA);
                LocalBroadcastManager.getInstance(ctx).sendBroadcast(intent);
            }
        } catch (Exception e) {
            Log.w(TAG, "Bad command: " + e.getMessage());
        }
    }
}
