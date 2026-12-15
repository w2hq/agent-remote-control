import type { ReactNode } from "react";
import { Frame } from "adg";
import { Field as KitField, Input as KitInput } from "@/components/kit";
import { fieldForms } from "../fixtures/inputs";

export function Input({
  value,
  placeholder,
  invalid = false,
  truncate = false,
  className: extra = "",
}: {
  value?: string;
  placeholder?: string;
  invalid?: boolean;
  truncate?: boolean;
  className?: string;
}) {
  return (
    <KitInput
      defaultValue={value}
      placeholder={placeholder}
      readOnly
      aria-invalid={invalid || undefined}
      className={extra}
      inputClassName={truncate ? "truncate" : undefined}
    />
  );
}

export function Field({
  id,
  label,
  error,
  help,
  children,
  compact = false,
}: {
  id?: string;
  label: ReactNode;
  error?: string;
  help?: ReactNode;
  children?: ReactNode;
  compact?: boolean;
}) {
  return (
    <KitField
      id={id}
      label={label}
      error={error}
      help={help}
      compact={compact}
    >
      {children}
    </KitField>
  );
}

export default () => [
  <Frame
    width={280}
    variants={fieldForms.map(({ name, value, ...props }) => ({
      name: name === "default" ? "field" : `field-${name}`,
      children: (
        <Field {...props}>
          <Input value={value} invalid={!!props.error} />
        </Field>
      ),
    }))}
  />,
  <Frame
    width={280}
    variants={fieldForms.map(({ name, value, error }) => ({
      name: name === "default" ? "input" : `input-${name}`,
      children: <Input value={value} invalid={!!error} className="w-full" />,
    }))}
  />,
];
