import { searchIndex } from '../../lib/search-index';

export const GET = async () => new Response(JSON.stringify(await searchIndex('en')), { headers: { 'Content-Type': 'application/json' } });
