import { Eye, Folder, KeyRound, ShieldCheck } from "lucide-react";
import type { Collection } from "@/data/types";
import { cn } from "@/lib/utils";

export function CollectionTypeIcon({ collection, className }: { collection: Collection; className?: string }) {
  const Icon = collection.isSystem ? ShieldCheck : collection.type === "auth" ? KeyRound : collection.type === "view" ? Eye : Folder;
  return <Icon className={cn("size-4 shrink-0", className)} aria-hidden="true" />;
}
