"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useId } from "react";
import { Controller, useForm, type Control } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, TextField, useErrorText } from "@/components/form-field";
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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { createUser, newUserSchema, ROLES, type NewUser, type WithTemporaryPassword } from "@/lib/admin-users";
import { errorCode } from "@/lib/api";

const EMPTY: NewUser = { email: "", role: "member" };

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // Gets the new user with its temporary password.
  onCreated: (answer: WithTemporaryPassword) => void;
};

// Makes an account. The backend picks a temporary password, which the next
// dialog shows once.
export function CreateUserDialog({ open, onOpenChange, onCreated }: Props) {
  const t = useTranslations("Users");
  const form = useForm<NewUser>({ resolver: zodResolver(newUserSchema), defaultValues: EMPTY });

  function change(next: boolean) {
    if (!next) form.reset(EMPTY);
    onOpenChange(next);
  }

  async function submit(values: NewUser) {
    try {
      const answer = await createUser(values);
      form.reset(EMPTY);
      onCreated(answer);
    } catch (err) {
      if (errorCode(err) === "email_taken") {
        form.setError("email", { message: "emailTaken" }, { shouldFocus: true });
      } else if (!applyFieldErrors(err, form.setError, ["email", "role"])) {
        toast.error(t("createFailed"));
      }
    }
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t("createTitle")}</DialogTitle>
          <DialogDescription>{t("createDescription")}</DialogDescription>
        </DialogHeader>
        <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-4">
          <FieldGroup>
            <TextField control={form.control} name="email" type="email" label={t("email")} autoComplete="off" />
            <RoleField control={form.control} />
          </FieldGroup>
          <DialogFooter>
            <DialogClose asChild>
              <Button type="button" variant="outline">
                {t("cancel")}
              </Button>
            </DialogClose>
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t("add")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RoleField({ control }: { control: Control<NewUser> }) {
  const t = useTranslations("Users");
  const errorText = useErrorText();
  const id = useId();

  return (
    <Controller
      control={control}
      name="role"
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id}>{t("role")}</FieldLabel>
            <Select name={field.name} value={field.value} onValueChange={field.onChange}>
              <SelectTrigger
                id={id}
                className="w-full"
                ref={field.ref}
                onBlur={field.onBlur}
                aria-invalid={fieldState.invalid || undefined}
                aria-describedby={message ? `${id}-error` : undefined}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {ROLES.map((role) => (
                  <SelectItem key={role} value={role}>
                    {t(`roles.${role}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}
