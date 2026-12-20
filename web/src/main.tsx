import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { ApiError } from './api';
import { App } from './App';
import './index.css';

// a session that ends mid-use sends the user back to the login page
const onError = (err: Error) => {
  if (err instanceof ApiError && err.status === 401) queryClient.resetQueries({ queryKey: ['me'] });
};

const queryClient: QueryClient = new QueryClient({
  // a 401 on 'me' itself is how the layout learns to show the login page;
  // resetting it there would refetch it forever
  queryCache: new QueryCache({ onError: (err, query) => query.queryKey[0] !== 'me' && onError(err) }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: {
    queries: {
      retry: (count, err) => !(err instanceof ApiError && err.status < 500) && count < 2,
      refetchOnWindowFocus: true,
    },
  },
});

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <App />
    </QueryClientProvider>
  </StrictMode>,
);
