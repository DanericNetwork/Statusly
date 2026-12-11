"use client";

import { CopyIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useId, useState } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { binaryCommand, dockerCommand, type WithEnrollment } from "@/lib/agents";

type Props = {
  // Open while set.
  answer: WithEnrollment | null;
  onClose: () => void;
};

// Shows an enrollment token once, with the commands that enroll and start
// the agent. The backend keeps only the token's hash, so closing the dialog
// loses it for good.
export function EnrollmentDialog({ answer, onClose }: Props) {
  const t = useTranslations("Agents");
  const format = useFormatter();
  const id = useId();
  // The last answer stays while the dialog animates out.
  const [shown, setShown] = useState(answer);
  if (answer && answer !== shown) setShown(answer);

  async function copy(text: string, copied: "tokenCopied" | "commandsCopied") {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(t(copied));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  const enrollment = shown?.enrollment;
  const commands = enrollment
    ? { docker: dockerCommand(enrollment), binary: binaryCommand(enrollment) }
    : { docker: "", binary: "" };
  const expires = enrollment
    ? format.dateTime(new Date(enrollment.expires_at), { dateStyle: "medium", timeStyle: "short" })
    : "";

  return (
    <Dialog open={answer !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent showCloseButton={false} className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("enrollTitle", { name: shown?.agent.name ?? "" })}</DialogTitle>
          <DialogDescription>{t("enrollDescription", { expires })}</DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor={id}>{t("tokenLabel")}</FieldLabel>
          <div className="flex gap-2">
            <Input
              id={id}
              readOnly
              value={enrollment?.token ?? ""}
              className="font-mono"
              onFocus={(e) => e.currentTarget.select()}
            />
            <Button type="button" variant="outline" onClick={() => void copy(enrollment?.token ?? "", "tokenCopied")}>
              <CopyIcon />
              {t("copy")}
            </Button>
          </div>
        </Field>
        {/* min-w-0: the commands don't wrap, so without it they widen the dialog's grid. */}
        <Tabs defaultValue="docker" className="min-w-0">
          <TabsList aria-label={t("installMethod")}>
            <TabsTrigger value="docker">{t("docker")}</TabsTrigger>
            <TabsTrigger value="binary">{t("binary")}</TabsTrigger>
          </TabsList>
          {(["docker", "binary"] as const).map((kind) => (
            <TabsContent key={kind} value={kind} className="flex min-w-0 flex-col gap-2">
              <p className="text-sm text-muted-foreground">{t(kind === "docker" ? "dockerHint" : "binaryHint")}</p>
              <Textarea
                readOnly
                aria-label={t(kind === "docker" ? "dockerCommands" : "binaryCommands")}
                value={commands[kind]}
                spellCheck={false}
                wrap="off"
                className="font-mono text-xs md:text-xs"
                onFocus={(e) => e.currentTarget.select()}
              />
              <Button
                type="button"
                variant="outline"
                className="self-start"
                onClick={() => void copy(commands[kind], "commandsCopied")}
              >
                <CopyIcon />
                {t("copyCommands")}
              </Button>
            </TabsContent>
          ))}
        </Tabs>
        <DialogFooter>
          <DialogClose asChild>
            <Button type="button">{t("done")}</Button>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
