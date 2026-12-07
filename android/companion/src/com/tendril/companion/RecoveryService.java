package com.tendril.companion;

import android.app.*;
import android.content.*;
import android.content.pm.*;
import android.net.*;
import android.os.*;
import org.json.JSONObject;
import java.util.UUID;

public final class RecoveryService extends Service {
    static RecoveryService current;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private PendingIntent pending;
    private String nonce, operation;
    private long deadline;
    private PowerManager.WakeLock wake;
    private ConnectivityManager.NetworkCallback network;
    private String message = "Checking the agent…";
    private int failures;
    private boolean dashboardQueued;
    private final Runnable tick = () -> check("ensure");
    private final Runnable timedOut = () -> {
        clearPending();
        status("No reply from Termux. Check its permission and setup.", "reply_timeout");
        schedule(false);
    };

    @Override public void onCreate() {
        super.onCreate(); current = this;
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel("availability", "Agent availability", NotificationManager.IMPORTANCE_LOW));
        startForeground(141, notification());
        wake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "Tendril:recovery-check");
        wake.setReferenceCounted(false);
        network = new ConnectivityManager.NetworkCallback() {
            @Override public void onAvailable(Network n) { handler.post(() -> { handler.removeCallbacks(tick); handler.postDelayed(tick, 2000); }); }
        };
        try { getSystemService(ConnectivityManager.class).registerDefaultNetworkCallback(network); } catch (RuntimeException ignored) { network = null; }
    }
    @Override public int onStartCommand(Intent intent, int flags, int id) {
        String action = intent == null ? "check" : intent.getAction();
        if ("pause".equals(action)) { State.pause(this, "Recovery paused. Existing agent work keeps running."); stopSelf(); return START_NOT_STICKY; }
        if (!State.canResume(this)) { stopSelf(); return START_NOT_STICKY; }
        handler.removeCallbacks(tick);
        check("dashboard".equals(action) ? "dashboard" : "ensure");
        return START_STICKY;
    }
    private Notification notification() {
        PendingIntent open = PendingIntent.getActivity(this, 1, new Intent(this, MainActivity.class), PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        PendingIntent pause = PendingIntent.getService(this, 2, new Intent(this, RecoveryService.class).setAction("pause"), PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, "availability").setSmallIcon(R.drawable.ic_notification).setColor(0xff3b9b51)
                .setContentTitle("Tendril · Agent availability").setContentText(message).setContentIntent(open)
                .setOngoing(true).setOnlyAlertOnce(true).addAction(new Notification.Action.Builder(null, "Pause recovery", pause).build()).build();
    }
    private void status(String text, String code) {
        message = text;
        State.prefs(this).edit().putString("status", text).putLong("checked_at", System.currentTimeMillis()).apply();
        if (!code.equals(State.prefs(this).getString("last_code", ""))) { State.record(this, code); State.prefs(this).edit().putString("last_code", code).apply(); }
        getSystemService(NotificationManager.class).notify(141, notification());
    }
    private void check(String action) {
        if (!State.enabled(this)) return;
        if (pending != null) { if ("dashboard".equals(action)) dashboardQueued = true; return; }
        try {
            ApplicationInfo termux = getPackageManager().getApplicationInfo("com.termux", 0);
            if (!termux.enabled || (termux.flags & ApplicationInfo.FLAG_STOPPED) != 0) {
                status("Open Termux once to resume. Its stopped state is respected.", "termux_stopped"); schedule(false); return;
            }
            if (checkSelfPermission("com.termux.permission.RUN_COMMAND") != PackageManager.PERMISSION_GRANTED) {
                status("Allow Tendril to run the recovery helper in Termux.", "permission_needed"); schedule(false); return;
            }
            nonce = UUID.randomUUID().toString(); operation = action; deadline = SystemClock.elapsedRealtime() + 20000;
            Intent result = new Intent(this, ResultReceiver.class).setAction("com.tendril.companion.RESULT").setData(Uri.parse("tendril-result:" + nonce));
            pending = PendingIntent.getBroadcast(this, 0, result, PendingIntent.FLAG_ONE_SHOT | PendingIntent.FLAG_MUTABLE);
            Intent command = new Intent("com.termux.RUN_COMMAND").setClassName("com.termux", "com.termux.app.RunCommandService");
            command.putExtra("com.termux.RUN_COMMAND_PATH", "$PREFIX/bin/bash");
            command.putExtra("com.termux.RUN_COMMAND_ARGUMENTS", new String[]{"-c", "exec \"$HOME/.local/bin/tendril-companion\" \"$1\"", "tendril-companion", action});
            command.putExtra("com.termux.RUN_COMMAND_BACKGROUND", true);
            command.putExtra("com.termux.RUN_COMMAND_BACKGROUND_CUSTOM_LOG_LEVEL", "off");
            command.putExtra("com.termux.RUN_COMMAND_COMMAND_LABEL", "Tendril availability check");
            command.putExtra("com.termux.RUN_COMMAND_PENDING_INTENT", pending);
            wake.acquire(25000);
            handler.postDelayed(timedOut, 20000);
            if (startService(command) == null) throw new IllegalStateException("Termux unavailable");
        } catch (PackageManager.NameNotFoundException error) {
            clearPending(); status("Install and open Termux, then enroll this device.", "termux_missing"); schedule(false);
        } catch (RuntimeException error) {
            clearPending(); status("Android blocked the Termux request. Open Termux and check setup.", "request_blocked"); schedule(false);
        }
    }
    void receive(Intent intent) {
        if (pending == null || !State.enabled(this) || !Uri.parse("tendril-result:" + nonce).equals(intent.getData()) || SystemClock.elapsedRealtime() > deadline) return;
        String action = operation;
        clearPending();
        try {
            Bundle result = intent.getBundleExtra("result");
            // Termux uses Activity.RESULT_OK (-1), not exit status 0, for its
            // internal result code. Original lengths are decimal strings.
            if (result == null || result.getInt("exitCode", -1) != 0 || result.getInt("err", 0) != Activity.RESULT_OK) throw new IllegalArgumentException();
            String text = result.getString("stdout", "");
            long original = Long.parseLong(result.getString("stdout_original_length", Integer.toString(text.length())));
            if (text.length() > 4096 || original > 4096 || original < text.length()) throw new IllegalArgumentException();
            JSONObject value = new JSONObject(text);
            if (value.optInt("schema") != 1) throw new IllegalArgumentException();
            if ("dashboard".equals(action)) {
                boolean opened = MainActivity.openDashboard(value.optString("dashboard_url", ""));
                State.record(this, opened ? "dashboard_opened" : "dashboard_unavailable");
                if (!opened) android.widget.Toast.makeText(this, "Dashboard unavailable. Check the installed tray helper.", android.widget.Toast.LENGTH_LONG).show();
                schedule(true); return;
            }
            String agent = value.optString("agent", "unknown");
            String display;
            switch (agent) {
                case "connected": display = "Agent connected · recovery active"; break;
                case "reconnecting": display = "Agent running · waiting for controller"; break;
                case "starting": display = "Agent starting · checking again shortly"; break;
                case "paused": display = "Recovery paused inside Termux"; break;
                case "busy": display = "Another recovery check is in progress"; break;
                case "ambiguous": display = "Conflicting agent processes · manual review needed"; break;
                default: display = "Agent status unavailable · check Termux setup"; agent = "unknown";
            }
            State.prefs(this).edit().putString("agent", agent).putBoolean("supervisor", value.optBoolean("supervisor"))
                    .putBoolean("companion", value.optBoolean("companion")).putLong("observed_at", System.currentTimeMillis()).apply();
            status(display, "agent_" + agent);
            schedule("connected".equals(agent) || "reconnecting".equals(agent) || "starting".equals(agent));
        } catch (Exception error) { status("Recovery helper unavailable. Install it and allow external apps in Termux.", "helper_unavailable"); schedule(false); }
    }
    private void schedule(boolean healthy) {
        if (dashboardQueued) { dashboardQueued = false; handler.post(() -> check("dashboard")); return; }
        failures = healthy ? 0 : Math.min(failures + 1, 4);
        handler.removeCallbacks(tick);
        handler.postDelayed(tick, healthy ? 30000 : Math.min(300000, 30000L << failures));
    }
    private void clearPending() {
        handler.removeCallbacks(timedOut);
        if (pending != null) pending.cancel();
        pending = null; nonce = null;
        if (wake != null && wake.isHeld()) wake.release();
    }
    @Override public void onDestroy() {
        handler.removeCallbacksAndMessages(null); clearPending();
        if (network != null) try { getSystemService(ConnectivityManager.class).unregisterNetworkCallback(network); } catch (RuntimeException ignored) { }
        if (current == this) current = null;
        super.onDestroy();
    }
    @Override public IBinder onBind(Intent intent) { return null; }
}
