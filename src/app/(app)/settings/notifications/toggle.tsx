"use client";

import { useOptimistic, useTransition } from "react";
import { setPreferenceAction } from "@/app/actions/notify";

export function Toggle({ topic, channel, enabled, disabled, label }:
  { topic: string; channel: string; enabled: boolean; disabled: boolean; label: string }) {
  const [on, setOn] = useOptimistic(enabled);
  const [, start] = useTransition();
  return (
    <input type="checkbox" className="size-4 accent-[var(--accent)]" aria-label={label}
      checked={on} disabled={disabled}
      onChange={(e) => {
        const next = e.target.checked;
        start(async () => {
          setOn(next);
          await setPreferenceAction(topic, channel, next);
        });
      }} />
  );
}
