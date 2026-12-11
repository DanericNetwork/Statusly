import { AppShell } from "@/components/app-shell/app-shell";

// Every page in this group is signed in. The shell reads the session in the
// browser and shows the sign-in form instead of the page while signed out.
export default function AppLayout({ children }: LayoutProps<"/">) {
  return <AppShell>{children}</AppShell>;
}
