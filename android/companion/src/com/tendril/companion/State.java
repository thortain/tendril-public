package com.tendril.companion;

import android.app.ActivityManager;
import android.app.ApplicationExitInfo;
import android.content.Context;
import android.content.SharedPreferences;
import android.os.Build;
import org.json.JSONArray;
import org.json.JSONObject;

final class State {
    static SharedPreferences prefs(Context c) { return c.getSharedPreferences("availability", Context.MODE_PRIVATE); }
    static boolean enabled(Context c) { return prefs(c).getBoolean("enabled", false); }
    static void record(Context c, String code) {
        // Fixed diagnostic codes only. No command output, keys, identities or paths.
        try {
            JSONArray old = new JSONArray(prefs(c).getString("events", "[]")), next = new JSONArray();
            next.put(new JSONObject().put("at", System.currentTimeMillis()).put("code", code));
            for (int i = 0; i < Math.min(old.length(), 19); i++) next.put(old.get(i));
            prefs(c).edit().putString("events", next.toString()).apply();
        } catch (Exception ignored) { }
    }
    static void enable(Context c) {
        prefs(c).edit().putBoolean("enabled", true).putLong("resumed_at", System.currentTimeMillis()).commit();
        record(c, "recovery_enabled");
    }
    static void pause(Context c, String reason) {
        prefs(c).edit().putBoolean("enabled", false).putString("status", reason).commit();
        record(c, "recovery_paused");
    }
    static boolean canResume(Context c) {
        if (!enabled(c)) return false;
        if (Build.VERSION.SDK_INT >= 30) {
            try {
                long resumed = prefs(c).getLong("resumed_at", 0);
                ActivityManager am = c.getSystemService(ActivityManager.class);
                for (ApplicationExitInfo exit : am.getHistoricalProcessExitReasons(c.getPackageName(), 0, 8)) {
                    if (exit.getTimestamp() > resumed && exit.getReason() == ApplicationExitInfo.REASON_USER_REQUESTED) {
                        pause(c, "Stopped by Android or the user. Tap Keep agent available to resume.");
                        return false;
                    }
                }
            } catch (RuntimeException ignored) { }
        }
        return true;
    }
}
