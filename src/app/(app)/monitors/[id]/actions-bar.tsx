"use client";

import { useActionState } from "react";
import { runCheckAction, setPausedAction, deleteMonitorAction } from "@/app/actions/monitors";
import { Message, Submit } from "@/components/form";

export function ActionsBar({ id, paused }: { id: string; paused: boolean }) {
  const [state, run] = useActionState(runCheckAction.bind(null, id), {});
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-2">
        <form action={run}><Submit className="btn">Vérifier maintenant</Submit></form>
        <form action={setPausedAction.bind(null, id, !paused)}>
          <Submit className="btn-ghost">{paused ? "Reprendre" : "Mettre en pause"}</Submit>
        </form>
        <form action={deleteMonitorAction.bind(null, id)}
          onSubmit={(e) => { if (!confirm("Supprimer ce moniteur et son historique ?")) e.preventDefault(); }}>
          <Submit className="btn-danger">Supprimer</Submit>
        </form>
      </div>
      <Message state={state} />
    </div>
  );
}
