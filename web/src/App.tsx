import { createBrowserRouter, RouterProvider } from 'react-router';
import { Layout } from './components/Layout';
import { Empty } from './components/ui';
import { Approvals } from './pages/Approvals';
import { Audit } from './pages/Audit';
import { EditRunbook } from './pages/EditRunbook';
import { Login } from './pages/Login';
import { RunbookDetail } from './pages/RunbookDetail';
import { Runbooks } from './pages/Runbooks';
import { RunDetail } from './pages/RunDetail';
import { Runs } from './pages/Runs';
import { Schedules } from './pages/Schedules';
import { Tokens } from './pages/Tokens';
import { Webhooks } from './pages/Webhooks';

const router = createBrowserRouter([
  { path: '/login', element: <Login /> },
  {
    element: <Layout />,
    children: [
      { index: true, element: <Runbooks /> },
      { path: 'runbooks/:ns/:name', element: <RunbookDetail /> },
      { path: 'runbooks/:ns/:name/edit', element: <EditRunbook /> },
      { path: 'projects/:ns/new', element: <EditRunbook /> },
      { path: 'runs', element: <Runs /> },
      { path: 'runs/:ns/:name', element: <RunDetail /> },
      { path: 'approvals', element: <Approvals /> },
      { path: 'schedules', element: <Schedules /> },
      { path: 'webhooks', element: <Webhooks /> },
      { path: 'webhooks/:ns/:name/edit', element: <EditRunbook kind="webhook" /> },
      { path: 'projects/:ns/new-webhook', element: <EditRunbook kind="webhook" /> },
      { path: 'audit', element: <Audit /> },
      { path: 'tokens', element: <Tokens /> },
      { path: '*', element: <Empty title="Nothing here">This page does not exist.</Empty> },
    ],
  },
]);

export function App() {
  return <RouterProvider router={router} />;
}
