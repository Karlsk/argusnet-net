import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom';
import AppLayout from './components/Layout/AppLayout';
import Dashboard from './pages/Dashboard';
import Topology from './pages/Topology';
import Snapshots from './pages/Snapshots';
import Sync from './pages/Sync';
import Incidents from './pages/Incidents';
import AlertFilter from './pages/AlertFilter';
import AlertDedup from './pages/AlertDedup';
import AlertCorrelation from './pages/AlertCorrelation';
import AlertSimulator from './pages/AlertSimulator';
import AlertFeed from './pages/AlertFeed';
import Providers from './pages/Providers';
import Settings from './pages/Settings';

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route element={<AppLayout />}>
          <Route path="/" element={<Dashboard />} />
          <Route path="/topology" element={<Topology />} />
          <Route path="/incidents" element={<Incidents />} />
          <Route path="/alerts" element={<Navigate to="/alerts/feed" replace />} />
          <Route path="/alerts/feed" element={<AlertFeed />} />
          <Route path="/alerts/filter" element={<AlertFilter />} />
          <Route path="/alerts/dedup" element={<AlertDedup />} />
          <Route path="/alerts/correlation" element={<AlertCorrelation />} />
          <Route path="/alerts/simulator" element={<AlertSimulator />} />
          <Route path="/providers" element={<Providers />} />
          <Route path="/snapshots" element={<Snapshots />} />
          <Route path="/sync" element={<Sync />} />
          <Route path="/settings" element={<Settings />} />
        </Route>
      </Routes>
    </BrowserRouter>
  );
}
