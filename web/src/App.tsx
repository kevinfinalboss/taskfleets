import { createBrowserRouter, RouterProvider } from 'react-router';
import { Layout } from './components/Layout';
import { Empty } from './components/ui';
import { Approvals } from './pages/Approvals';
import { Login } from './pages/Login';
import { RunbookDetail } from './pages/RunbookDetail';
import { Runbooks } from './pages/Runbooks';
import { RunDetail } from './pages/RunDetail';
import { Runs } from './pages/Runs';
import { Schedules } from './pages/Schedules';

const router = createBrowserRouter([
  { path: '/login', element: <Login /> },
  {
    element: <Layout />,
    children: [
      { index: true, element: <Runbooks /> },
      { path: 'runbooks/:ns/:name', element: <RunbookDetail /> },
      { path: 'runs', element: <Runs /> },
      { path: 'runs/:ns/:name', element: <RunDetail /> },
      { path: 'approvals', element: <Approvals /> },
      { path: 'schedules', element: <Schedules /> },
      { path: '*', element: <Empty title="Nothing here">This page does not exist.</Empty> },
    ],
  },
]);

export function App() {
  return <RouterProvider router={router} />;
}
