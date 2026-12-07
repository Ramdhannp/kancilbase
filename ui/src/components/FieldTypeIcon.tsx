import { Braces, Calendar, CircleDot, Hash, Link2, Paperclip, ToggleLeft, Type, type LucideIcon } from "lucide-react";
import type { FieldType } from "@/data/types";
import { cn } from "@/lib/utils";

const icons: Record<FieldType, LucideIcon> = {
  text: Type,
  number: Hash,
  bool: ToggleLeft,
  date: Calendar,
  json: Braces,
  relation: Link2,
  file: Paperclip,
  select: CircleDot,
};

export function FieldTypeIcon({ type, className }: { type: FieldType; className?: string }) {
  const Icon = icons[type];
  return <Icon className={cn("size-3.5 shrink-0", className)} aria-hidden="true" />;
}
