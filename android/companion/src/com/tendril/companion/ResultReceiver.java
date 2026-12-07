package com.tendril.companion;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

public final class ResultReceiver extends BroadcastReceiver {
    @Override public void onReceive(Context context, Intent intent) {
        // Explicit one-shot PendingIntent is the only external entry point.
        RecoveryService current = RecoveryService.current;
        if (current != null) current.receive(intent);
    }
}
