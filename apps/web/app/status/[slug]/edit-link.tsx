"use client";

import { PencilIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { Button } from "@/components/ui/button";
import { listStatusPages } from "@/lib/status-pages";

// A way into the editor for someone signed in who is looking at a public
// status page. The public API leaves out the page's id, so it comes from the
// list only a signed-in user can read. Visitors get an error there, and for
// them, as after any other failure, nothing shows.
export function EditLink({ slug }: { slug: string }) {
  const t = useTranslations("PublicStatus");
  const [found, setFound] = useState<{ slug: string; id: number } | null>(null);

  useEffect(() => {
    let stale = false;
    listStatusPages()
      .then((pages) => {
        const page = pages.find((p) => p.slug === slug);
        if (!stale && page) setFound({ slug, id: page.id });
      })
      .catch(() => {});
    return () => {
      stale = true;
    };
  }, [slug]);

  if (found?.slug !== slug) return null;
  return (
    <Button asChild variant="outline" size="sm" className="mr-auto">
      <Link href={`/status-pages/${found.id}`}>
        <PencilIcon aria-hidden />
        {t("editPage")}
      </Link>
    </Button>
  );
}
