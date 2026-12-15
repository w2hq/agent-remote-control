import { Frame } from "adg";
import { RecordEmpty } from "@/components/ui/RecordDetail";

export default () => [
  <Frame
    width={512}
    variants={[
      {
        name: "detail",
        children: (
          <div>
            <section data-variant="record">Review changes</section>
            <p className="text-meta text-text-tertiary">Today</p>
          </div>
        ),
      },
      { name: "empty", children: <RecordEmpty>No coordination records</RecordEmpty> },
    ]}
  />,
];
