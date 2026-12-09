import { BrowserRouter, Route, Routes } from 'react-router-dom'
import { Layout } from './components/Layout'
import { Login, Setup } from './pages/Auth'
import { Endpoints } from './pages/Endpoints'
import { Browse } from './pages/Browse'
import { Notify } from './pages/Notify'
import { Overview } from './pages/Overview'
import { Runs } from './pages/Runs'
import { Repos } from './pages/Repos'
import { Tasks } from './pages/Tasks'

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/setup" element={<Setup />} />
        <Route element={<Layout />}>
          <Route index element={<Overview />} />
          <Route path="tasks" element={<Tasks />} />
          <Route path="repos" element={<Repos />} />
          <Route path="endpoints" element={<Endpoints />} />
          <Route path="runs" element={<Runs />} />
          <Route path="browse" element={<Browse />} />
          <Route path="notify" element={<Notify />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}
