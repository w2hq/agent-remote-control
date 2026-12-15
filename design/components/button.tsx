import type { ReactNode } from "react";
import { Frame, Icon } from "adg";
import { Button as KitButton, cn } from "@/components/kit";
import { buttonForms } from "../fixtures/buttons";

export type ButtonProps = {
  variant?:
    "primary" | "secondary" | "ghost" | "link" | "danger" | "danger-outline";
  busy?: boolean;
  presentation?: "record-link";
  anchor?: string;
  to?: string;
  disabled?: boolean;
  icon?: string;
  children?: ReactNode;
  className?: string;
};

export function Button({
  variant = "secondary",
  presentation,
  busy = false,
  anchor,
  to,
  disabled,
  icon,
  children,
  className: extra = "",
}: ButtonProps) {
  return (
    <KitButton
      variant={variant}
      busy={busy}
      disabled={disabled}
      data-adg-id={anchor}
      data-adg-to={disabled || busy ? undefined : to}
      className={cn(
        presentation === "record-link" && "text-accent! text-meta!",
        extra,
      )}
    >
      {!busy && icon && (
        <Icon name={icon} className="size-(--control-icon-size)" />
      )}
      {children}
    </KitButton>
  );
}

export default () => (
  <Frame
    variants={buttonForms.map(({ name, text, ...props }) => ({
      name,
      children: <Button {...props}>{text}</Button>,
    }))}
  />
);
