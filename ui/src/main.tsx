import React from "react";
import ReactDOM from "react-dom/client";
import { RouterProvider } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { router } from "./routes";
import { queryClient } from "./api/config";
import { getLayout } from "./api/client";
import { sseClient } from "./api/sse";
import { useAgentStore } from "./store/agentStore";
import { installBrowserDiagnostics } from "./lib/browserDiagnostics";
import "./styles/index.css";
import { AppearanceRoot } from "./features/appearance/AppearanceRoot";

installBrowserDiagnostics();
sseClient.connect();
const initialOrder = useAgentStore.getState().order;
void getLayout().then((layout) => {
  const store = useAgentStore.getState();
  if (store.order === initialOrder) store.setOrder(layout.order);
}).catch(() => {
  // The grid reports layout read errors. Other routes keep the stable fallback order.
});

ReactDOM.createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      <AppearanceRoot />
      <RouterProvider router={router} />
    </QueryClientProvider>
  </React.StrictMode>,
);
