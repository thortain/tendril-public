package com.tendril.companion;

import android.Manifest;
import android.app.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.net.*;
import android.os.*;
import android.provider.Settings;
import android.view.*;
import android.widget.*;
import org.json.*;
import java.text.DateFormat;
import java.util.Date;

public final class MainActivity extends Activity {
    private static MainActivity visible;
    private LinearLayout body;
    private TextView agent, policy, adb, events;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable refresh = new Runnable() { public void run() { render(); handler.postDelayed(this, 2000); } };
    private int dp(int n) { return (int)(n * getResources().getDisplayMetrics().density + .5f); }
    private TextView text(String value, int size, boolean bold) {
        TextView view = new TextView(this); view.setText(value); view.setTextSize(size); view.setTextColor(0xff173e2e);
        view.setPadding(0, dp(5), 0, dp(5)); if (bold) view.setTypeface(null, Typeface.BOLD); return view;
    }
    private LinearLayout card(String title) {
        LinearLayout card = new LinearLayout(this); card.setOrientation(LinearLayout.VERTICAL); card.setPadding(dp(18), dp(16), dp(18), dp(16));
        GradientDrawable bg = new GradientDrawable(); bg.setColor(Color.WHITE); bg.setCornerRadius(dp(14)); card.setBackground(bg);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2); params.bottomMargin = dp(16); body.addView(card, params);
        card.addView(text(title, 18, true)); return card;
    }
    private void button(LinearLayout parent, String title, Runnable action) {
        boolean primary = "Keep agent available".equals(title);
        Button b = new Button(this); b.setText(title); b.setAllCaps(false); b.setTextColor(primary ? Color.WHITE : 0xff173e2e);
        GradientDrawable bg = new GradientDrawable(); bg.setColor(primary ? 0xff277940 : Color.WHITE); bg.setCornerRadius(dp(9)); bg.setStroke(dp(1), 0xffcad9ce);
        b.setBackground(new RippleDrawable(ColorStateList.valueOf(0x223b9b51), bg, null)); b.setStateListAnimator(null); b.setMinHeight(dp(46)); b.setPadding(dp(12), dp(10), dp(12), dp(10));
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2); params.topMargin = dp(6);
        parent.addView(b, params); b.setOnClickListener(v -> action.run());
    }
    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        getWindow().setStatusBarColor(0xfff2f6f3); getWindow().setNavigationBarColor(0xfff2f6f3);
        ScrollView scroll = new ScrollView(this); scroll.setFillViewport(true); scroll.setBackgroundColor(0xfff2f6f3);
        body = new LinearLayout(this); body.setOrientation(LinearLayout.VERTICAL); body.setPadding(dp(22), dp(30), dp(22), dp(26)); scroll.addView(body); setContentView(scroll);
        if (Build.VERSION.SDK_INT >= 30) scroll.post(() -> {
            WindowInsetsController bars = getWindow().getInsetsController();
            int light = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
            if (bars != null) bars.setSystemBarsAppearance(light, light);
        });
        else getWindow().getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        scroll.setOnApplyWindowInsetsListener((v, insets) -> {
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets bars = insets.getInsets(WindowInsets.Type.systemBars());
                body.setPadding(dp(22) + bars.left, dp(20) + bars.top, dp(22) + bars.right, dp(20) + bars.bottom);
            }
            return insets;
        });
        LinearLayout heading = new LinearLayout(this); heading.setGravity(Gravity.CENTER_VERTICAL);
        ImageView logo = new ImageView(this); logo.setImageResource(R.drawable.tendril_logo); logo.setContentDescription("Tendril"); heading.addView(logo, new LinearLayout.LayoutParams(dp(52), dp(52)));
        TextView title = text("  Tendril", 30, true); heading.addView(title); body.addView(heading);
        body.addView(text("Keep this device within reach.", 16, false));
        LinearLayout agentCard = card("Agent availability"); agent = text("Checking…", 16, false); agentCard.addView(agent);
        button(agentCard, "Keep agent available", () -> enable());
        button(agentCard, "Check now", () -> { if (State.enabled(this)) start("check"); else Toast.makeText(this, "Enable recovery first.", Toast.LENGTH_SHORT).show(); });
        button(agentCard, "Open dashboard", () -> { if (State.enabled(this)) { start("dashboard"); Toast.makeText(this, "Opening local dashboard…", Toast.LENGTH_SHORT).show(); } else Toast.makeText(this, "Enable recovery first, then open the dashboard.", Toast.LENGTH_SHORT).show(); });
        button(agentCard, "Pause recovery", () -> { State.pause(this, "Recovery paused. Existing agent work keeps running."); stopService(new Intent(this, RecoveryService.class)); render(); });
        Switch boot = new Switch(this); boot.setText("Resume recovery after restart"); boot.setChecked(State.prefs(this).getBoolean("boot", false)); boot.setPadding(0, dp(10), 0, dp(10));
        boot.setOnCheckedChangeListener((b, checked) -> State.prefs(this).edit().putBoolean("boot", checked).commit()); agentCard.addView(boot);
        agentCard.addView(text("Starts after Android unlocks, when recovery is enabled. Android may still stop apps; this is not an always-on guarantee.", 13, false));
        LinearLayout battery = card("Background access"); policy = text("", 15, false); battery.addView(policy);
        button(battery, "Battery settings", () -> open(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)));
        button(battery, "Termux settings", () -> open(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:com.termux"))));
        button(battery, "Open Termux", () -> { Intent i = getPackageManager().getLaunchIntentForPackage("com.termux"); if (i != null) open(i); else Toast.makeText(this, "Install Termux first.", Toast.LENGTH_SHORT).show(); });
        LinearLayout debug = card("ADB access"); adb = text("", 15, false); debug.addView(adb);
        debug.addView(text("Debugging enabled does not prove a paired controller is connected. Agent and ADB are separate routes.", 13, false));
        button(debug, "Developer settings", () -> open(new Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS)));
        LinearLayout setup = card("Setup and recovery");
        setup.addView(text("1. Enroll the agent in Termux.\n2. Install Tendril's recovery helper.\n3. Enable allow-external-apps in Termux properties.\n4. Allow Tendril to run commands in Termux.\n5. Exempt both apps from battery optimisation if continuous access is needed.", 14, false));
        setup.addView(text("The helper can start the installed agent and open its local dashboard. It does not copy credentials or grant ADB access.", 13, false));
        button(setup, "Tendril permissions", () -> open(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + getPackageName()))));
        LinearLayout log = card("Recent checks"); events = text("", 13, false); log.addView(events);
    }
    private void enable() {
        if (checkSelfPermission("com.termux.permission.RUN_COMMAND") != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{"com.termux.permission.RUN_COMMAND"}, 1); return;
        }
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 2); return;
        }
        State.enable(this); start("check"); render();
    }
    @Override public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code != 1 && code != 2) return;
        if (results.length > 0 && results[0] == PackageManager.PERMISSION_GRANTED) enable();
        else {
            State.pause(this, "Recovery needs Termux access and visible notifications. Review Tendril permissions to continue.");
            stopService(new Intent(this, RecoveryService.class)); render();
        }
    }
    private void start(String action) {
        try { startForegroundService(new Intent(this, RecoveryService.class).setAction(action)); }
        catch (RuntimeException error) { State.prefs(this).edit().putString("status", "Android blocked startup. Check app permissions.").apply(); }
    }
    private void open(Intent intent) { try { startActivity(intent); } catch (RuntimeException error) { Toast.makeText(this, "This settings page is unavailable on this device.", Toast.LENGTH_LONG).show(); } }
    private String debugging(String key) { try { return Settings.Global.getInt(getContentResolver(), key, 0) == 1 ? "enabled" : "off"; } catch (RuntimeException e) { return "not readable"; } }
    private void render() {
        if (agent == null) return;
        SharedPreferences p = State.prefs(this); long observed = p.getLong("observed_at", 0), now = System.currentTimeMillis();
        String message = p.getString("status", "Recovery is off. Complete setup, then tap Keep agent available.");
        boolean oldAgentReport = p.getString("last_code", "").startsWith("agent_") && observed != 0 && now - observed > 90000;
        if (State.enabled(this) && (RecoveryService.current == null || oldAgentReport)) message = "No fresh status. Open Termux or tap Check now.";
        agent.setText(message);
        PowerManager power = getSystemService(PowerManager.class);
        String ours = power.isIgnoringBatteryOptimizations(getPackageName()) ? "unrestricted" : "optimised";
        String termux = power.isIgnoringBatteryOptimizations("com.termux") ? "unrestricted" : "optimised";
        policy.setText("Tendril: " + ours + "\nTermux: " + termux + "\nContinuous access uses more battery.");
        adb.setText("USB debugging: " + debugging("adb_enabled") + "\nWireless debugging: " + debugging("adb_wifi_enabled") + "\n" + (Build.VERSION.SDK_INT >= 37 ? "Android 17+: trusted-network reconnection supported when paired." : "Android " + Build.VERSION.RELEASE + ": wireless reconnection depends on device settings."));
        StringBuilder history = new StringBuilder();
        try { JSONArray a = new JSONArray(p.getString("events", "[]")); for (int i = 0; i < Math.min(a.length(), 6); i++) { JSONObject e = a.getJSONObject(i); history.append(DateFormat.getTimeInstance(DateFormat.SHORT).format(new Date(e.getLong("at")))).append("  ").append(e.getString("code").replace('_', ' ')).append('\n'); } } catch (Exception ignored) { }
        events.setText(history.length() == 0 ? "No checks yet." : history.toString().trim());
    }
    static boolean openDashboard(String value) {
        // The ticket stays in memory and goes only to the foreground user's
        // browser. Never accept arbitrary URLs or launch after leaving the app.
        if (visible == null || !value.matches("http://127\\.0\\.0\\.1:9460/(?:\\?launch=[A-Za-z0-9_-]{43})?#connect=[A-Za-z0-9_-]{43}")) return false;
        visible.open(new Intent(Intent.ACTION_VIEW, Uri.parse(value)));
        return true;
    }
    @Override protected void onResume() { super.onResume(); visible = this; handler.post(refresh); }
    @Override protected void onPause() { if (visible == this) visible = null; handler.removeCallbacks(refresh); super.onPause(); }
}
