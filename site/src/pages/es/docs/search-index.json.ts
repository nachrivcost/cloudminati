import { searchIndex } from '../../../lib/search-index';

export const GET = async () => new Response(JSON.stringify(await searchIndex('es')), { headers: { 'Content-Type': 'application/json' } });
