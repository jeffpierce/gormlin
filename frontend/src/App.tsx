import { Layout } from './shell/Layout';

// The shell is available while the host owns automatic startup. Diagnostics
// and native window controls use their actual early owners during that work.
export default function App() {
	return <Layout />;
}
