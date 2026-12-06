import axios from 'axios';
import { useAuthStore } from '../store/auth';
import { ClusterClient, createAuthenticatedTransport } from './clusterClient';

const rawUrls = import.meta.env.VITE_MSMP_SERVER_URLS || '';
const configuredUrls = rawUrls.split(',').map(url => url.trim()).filter(Boolean);
const urls = configuredUrls.length
  ? configuredUrls
  : [import.meta.env.VITE_MSMP_SERVER_URL || window.location.origin];

const clusterClient = new ClusterClient(urls, {
  transport: createAuthenticatedTransport({ transport: axios, getAuth: useAuthStore.getState }),
});

// Named and default imports share the same instance and its prototype methods.
export const client = clusterClient;
export default clusterClient;
