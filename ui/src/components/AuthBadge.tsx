import type { AuthContext } from "@/data/realtime";
import { Badge } from "@/components/ui/badge";
import { authLabel } from "@/lib/realtime";

export function AuthBadge({ auth }: { auth: AuthContext }) {
  const tone = auth.kind === "anon" ? "neutral" : auth.kind === "superuser" ? "accent" : "info";
  return (
    <Badge tone={tone} className="font-mono">
      {authLabel(auth)}
    </Badge>
  );
}
