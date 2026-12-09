import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { AppShell } from './components/shell/AppShell'
import { Login, Setup } from './pages/Auth'
import { Browse } from './pages/Browse'
import { Endpoints } from './pages/Endpoints'
import { Notify } from './pages/Notify'
import { Overview } from './pages/Overview'
import { Placeholder } from './pages/Placeholder'
import { Repos } from './pages/Repos'
import { Runs } from './pages/Runs'
import { Tasks } from './pages/Tasks'

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/setup" element={<Setup />} />
        <Route element={<AppShell />}>
          <Route index element={<Overview />} />
          <Route path="tasks" element={<Tasks />} />
          <Route path="tasks/new" element={<Placeholder title="新建任务" />} />
          <Route path="tasks/:id" element={<Placeholder title="任务详情" />} />
          <Route path="browse" element={<Browse />} />
          <Route path="runs" element={<Runs />} />
          <Route path="storage" element={<Endpoints />} />
          <Route path="repos" element={<Repos />} />
          <Route path="notify" element={<Notify />} />
          <Route path="endpoints" element={<Navigate to="/storage" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}
