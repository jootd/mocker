import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter, Navigate, RouterProvider } from "react-router";
import { Toaster } from "sonner";
import { ApiError } from "./api";
import { Gate } from "./auth";
import { EndpointPage } from "./endpoint";
import "./index.css";
import { LogPage } from "./log";
import { ProjectHome, Shell, Welcome } from "./shell";
import { SocketPage } from "./socket/page"; // websocket:

const client = new QueryClient({
  defaultOptions: {
    queries: { retry: (n, e) => n < 2 && (e as ApiError).status === 0, networkMode: "always" },
  },
});

const router = createBrowserRouter(
  [
    {
      element: <Shell />,
      children: [
        { path: "/", element: <Welcome /> },
        { path: "/p/:pid", element: <ProjectHome /> },
        { path: "/p/:pid/e/:eid", element: <EndpointPage /> },
        { path: "/p/:pid/ws/:eid", element: <SocketPage /> }, // websocket:
        { path: "/p/:pid/log", element: <LogPage /> },
        { path: "*", element: <Navigate to="/" replace /> },
      ],
    },
  ],
  { basename: "/_mocker" },
);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <Gate>
        <RouterProvider router={router} />
      </Gate>
      <Toaster
        theme="dark"
        position="bottom-right"
        toastOptions={{ style: { background: "var(--color-raised)", border: "1px solid var(--color-line-strong)", color: "var(--color-ink)", fontFamily: "var(--font-sans)" } }}
      />
    </QueryClientProvider>
  </StrictMode>,
);
